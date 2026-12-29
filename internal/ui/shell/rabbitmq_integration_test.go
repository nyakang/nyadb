package shell

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/services/rabbitmq"
)

func TestRabbitMQPublicConnectionAndConsole(t *testing.T) {
	if os.Getenv("NYADB_RABBITMQ_SHELL_IT") != "1" {
		t.Skip("requires explicit disposable RabbitMQ broker")
	}
	s, tt, service, _ := profileTestState(t)
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	s.runtime.Register(connections.RabbitMQ, dbruntime.ProviderFunc(rabbitmq.OpenSession))
	p, err := connections.Defaults(connections.RabbitMQ)
	if err != nil {
		t.Fatal(err)
	}
	p.Name, p.Host, p.Port, p.Username = "RabbitMQ live", "127.0.0.1", 5672, "nyadb"
	p.RabbitMQOptions.Queue, p.RabbitMQOptions.RoutingKey = "nyadb-shell", "nyadb-shell"
	p, err = service.Create(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Set(p.ID, "", "nyadb"); err != nil {
		t.Fatal(err)
	}
	s.loadProfiles()
	s.selectProfileByName(p.Name)
	s.startMySQLSession(ui.Services{})
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && s.sessions.StatusFor(p.ID) == "连接中" {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if s.sessions.StatusFor(p.ID) != "已连接" {
		t.Fatalf("RabbitMQ connection failed: %s", s.sessions.Current().Error)
	}
	raw, err := s.runtime.Underlying(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	provider, ok := raw.(*rabbitmq.Session)
	if !ok {
		t.Fatal("RabbitMQ workspace provider unavailable")
	}
	if err := provider.DeclareQueue(context.Background(), "nyadb-shell"); err != nil {
		t.Fatal(err)
	}
	if err := provider.Publish(context.Background(), "", "nyadb-shell", []byte("hello rabbit")); err != nil {
		t.Fatal(err)
	}
	if !s.OpenRabbitMQConsole(p.ID) || s.currentTab().kind != tabMQ {
		t.Fatal("RabbitMQ console tab did not open")
	}
	for i := 0; i < 200; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("队列") {
			break
		}
	}
	for _, label := range []string{"队列", "声明队列", "删除队列", "清除积压", "声明 Exchange", "删除 Exchange", "绑定队列", "解除绑定", "发布消息", "开始实时接收", "RabbitMQ"} {
		if !tt.HasText(label) {
			t.Fatalf("console missing %q", label)
		}
	}
	if err := tt.Click("开始实时接收"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("hello rabbit") {
			break
		}
	}
	if !tt.HasText("hello rabbit") {
		t.Fatal("RabbitMQ console did not receive published message")
	}
	if err := tt.Click("暂停实时接收"); err != nil {
		t.Fatal(err)
	}
	if err := provider.Publish(context.Background(), "", "nyadb-shell", []byte("discarded rabbit")); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("清除积压"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("队列积压已清除") {
			break
		}
	}
	if !tt.HasText("队列积压已清除") {
		t.Fatal("RabbitMQ console did not purge queue")
	}
	setTestInput(t, tt, "Exchange", "nyadb-shell-exchange")
	if err := tt.Click("声明 Exchange"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("Exchange 已声明") {
			break
		}
	}
	if !tt.HasText("Exchange 已声明") {
		t.Fatal("RabbitMQ console did not declare exchange")
	}
	if err := tt.Click("绑定队列"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("队列已绑定") {
			break
		}
	}
	if !tt.HasText("队列已绑定") {
		t.Fatal("RabbitMQ console did not bind queue")
	}
	if err := tt.Click("解除绑定"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("队列绑定已解除") {
			break
		}
	}
	if !tt.HasText("队列绑定已解除") {
		t.Fatal("RabbitMQ console did not unbind queue")
	}
	if err := tt.Click("删除 Exchange"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("Exchange 已删除") {
			break
		}
	}
	if !tt.HasText("Exchange 已删除") {
		t.Fatal("RabbitMQ console did not delete exchange")
	}
	if err := tt.Click("删除队列"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("队列已删除") {
			break
		}
	}
	if !tt.HasText("队列已删除") {
		t.Fatal("RabbitMQ console did not delete queue")
	}
	if _, ok := raw.(contract.Session); !ok {
		t.Fatal("runtime did not publish contract session")
	}
}
