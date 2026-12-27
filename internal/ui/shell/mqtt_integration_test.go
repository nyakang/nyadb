package shell

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	mqttsvc "github.com/nyakang/nyadb/internal/services/mqtt"
)

func TestMQTTPublicConnectionUIAndExplicitRecoveryFixture(t *testing.T) {
	if os.Getenv("NYADB_MQTT_SHELL_IT") != "1" {
		t.Skip("requires explicit disposable MQTT broker")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_MQTT_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_MQTT_PORT required")
	}
	s, tt, service, _ := profileTestState(t)
	s.runtime.Register(connections.MQTT, dbruntime.ProviderFunc(func(ctx context.Context, p connections.Profile, secret string) (contract.Session, error) {
		return mqttsvc.OpenSession(ctx, p, secret)
	}))
	p, _ := connections.Defaults(connections.MQTT)
	p.Name = "MQTT live"
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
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
	if status := s.sessions.StatusFor(p.ID); status != "已连接" {
		t.Fatalf("MQTT UI connection failed: %s", s.sessions.Current().Error)
	}
	if s.sessions.Current().Kind != connections.MQTT {
		t.Fatal("UI lost MQTT identity")
	}
	if !s.OpenMQTTConsole(p.ID) || s.currentTab().kind != tabMQTT {
		t.Fatal("MQTT console tab did not open")
	}
	tt.Frame()
	for _, label := range []string{"主题", "消息内容", "订阅", "发布"} {
		if !tt.HasText(label) {
			t.Fatalf("MQTT console missing %q", label)
		}
	}
	s.disconnectMySQLProfile(p.ID)
	if s.sessions.StatusFor(p.ID) == "已连接" {
		t.Fatal("MQTT disconnect did not settle")
	}
}
