package shell

import (
	"context"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	pulsarsvc "github.com/nyakang/nyadb/internal/services/pulsar"
	"os"
	"testing"
	"time"
)

func TestPulsarPublicConnectionAndConsole(t *testing.T) {
	if os.Getenv("NYADB_PULSAR_SHELL_IT") != "1" {
		t.Skip("requires explicit disposable Pulsar broker")
	}
	s, tt, service, _ := profileTestState(t)
	s.runtime.Register(connections.Pulsar, dbruntime.ProviderFunc(pulsarsvc.OpenSession))
	p, err := connections.Defaults(connections.Pulsar)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "Pulsar live"
	p.Host = "127.0.0.1"
	p.Port = 26650
	p.PulsarOptions.AdminPort = 28080
	p.PulsarOptions.Topic = "nyadb-shell-topic"
	p.PulsarOptions.Subscription = "nyadb-shell-sub"
	p, err = service.Create(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	s.loadProfiles()
	s.selectProfileByName(p.Name)
	s.startMySQLSession(ui.Services{})
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && s.sessions.StatusFor(p.ID) == "连接中" {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if s.sessions.StatusFor(p.ID) != "已连接" {
		t.Fatalf("Pulsar connection failed: %s", s.sessions.Current().Error)
	}
	if !s.OpenPulsarConsole(p.ID) || s.currentTab().kind != tabMQ {
		t.Fatal("Pulsar console did not open")
	}
	for i := 0; i < 200; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("Pulsar") {
			break
		}
	}
	for _, label := range []string{"队列", "声明队列", "删除队列", "发布消息", "订阅", "创建订阅", "重置到最早", "跳过积压", "删除订阅", "开始实时接收"} {
		if !tt.HasText(label) {
			t.Fatalf("Pulsar console missing %q", label)
		}
	}
}
