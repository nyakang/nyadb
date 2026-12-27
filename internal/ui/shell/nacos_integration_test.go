package shell

import (
	"context"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	nacossvc "github.com/nyakang/nyadb/internal/services/nacos"
	"os"
	"strconv"
	"testing"
	"time"
)

func TestNacosPublicConnectionUIAndExplicitRecoveryFixture(t *testing.T) {
	if os.Getenv("NYADB_NACOS_SHELL_IT") != "1" {
		t.Skip("requires explicit disposable Nacos server")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_NACOS_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_NACOS_PORT required")
	}
	s, tt, service, _ := profileTestState(t)
	s.runtime.Register(connections.Nacos, dbruntime.ProviderFunc(func(ctx context.Context, p connections.Profile, secret string) (contract.Session, error) {
		return nacossvc.OpenSession(ctx, p, secret)
	}))
	p, _ := connections.Defaults(connections.Nacos)
	p.Name = "Nacos live"
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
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
	if status := s.sessions.StatusFor(p.ID); status != "已连接" {
		t.Fatalf("Nacos UI connection failed: %s", s.sessions.Current().Error)
	}
	if s.sessions.Current().Kind != connections.Nacos {
		t.Fatal("UI lost Nacos identity")
	}
	s.disconnectMySQLProfile(p.ID)
	if s.sessions.StatusFor(p.ID) == "已连接" {
		t.Fatal("Nacos disconnect did not settle")
	}
}
