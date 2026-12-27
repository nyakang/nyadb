package shell

import (
	"context"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	rmqsvc "github.com/nyakang/nyadb/internal/services/rocketmq"
	"os"
	"testing"
	"time"
)

func TestRocketMQPublicConnectionAndConsole(t *testing.T) {
	if os.Getenv("NYADB_ROCKETMQ_SHELL_IT") != "1" {
		t.Skip("requires explicit disposable RocketMQ broker")
	}
	s, tt, service, _ := profileTestState(t)
	s.runtime.Register(connections.RocketMQ, dbruntime.ProviderFunc(rmqsvc.OpenSession))
	p, err := connections.Defaults(connections.RocketMQ)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "RocketMQ live"
	p.Host = "127.0.0.1"
	p.Port = 9876
	p.RocketMQOptions.Topic = "nyadb-shell-topic"
	p.RocketMQOptions.GroupID = "nyadb-shell-group"
	p, err = service.Create(context.Background(), p)
	if err != nil {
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
		t.Fatalf("RocketMQ connection failed: %s", s.sessions.Current().Error)
	}
	if !s.OpenRocketMQConsole(p.ID) || s.currentTab().kind != tabMQ {
		t.Fatal("RocketMQ console did not open")
	}
	for i := 0; i < 200; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("RocketMQ") || tt.HasText("Apache RocketMQ") {
			break
		}
	}
	for _, label := range []string{"队列", "声明队列", "发布消息", "开始实时接收"} {
		if !tt.HasText(label) {
			t.Fatalf("RocketMQ console missing %q", label)
		}
	}
}
