package connectioneditor

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

func TestNativeEditorSavedProfileConnection(t *testing.T) {
	for _, tc := range []struct {
		flag, uri string
		kind      connections.Kind
	}{
		{"NYADB_NEBULA_IT", "nebula://root:nebula@127.0.0.1:9669/default_space", connections.NebulaGraph},
		{"NYADB_IGNITE3_IT", "ignite3://127.0.0.1:10800/PUBLIC", connections.Ignite3},
		{"NYADB_IGNITE_IT", "ignite://127.0.0.1:10800/PUBLIC", connections.Ignite},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			if os.Getenv(tc.flag) != "1" {
				t.Skip("requires dedicated native fixture")
			}
			path := filepath.Join(t.TempDir(), "profiles.sqlite")
			vault := &memoryCredentialVault{secrets: map[string]string{}}
			manager := dbruntime.New()
			defer manager.Close()
			dbruntime.RegisterBuiltins(manager, nil)
			var checked atomic.Bool
			probe := func(ctx context.Context, p connections.Profile, password string) error {
				err := manager.Test(ctx, p, password)
				checked.Store(err == nil)
				return err
			}
			open := func() (*State, *connections.Service, func()) {
				db, err := localdb.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				service := connections.NewService(localdb.NewProfileStore(db))
				editor := New(Dependencies{Profiles: service, Vault: vault, TestConnection: probe})
				return editor, service, func() {
					editor.Close()
					if err := db.Close(); err != nil {
						t.Error(err)
					}
				}
			}
			s, service, closeEditor := open()
			if err := s.ImportURI(tc.uri); err != nil {
				t.Fatal(err)
			}
			s.connectionSavePassword = s.connectionSecret != ""
			s.Save()
			profiles, err := service.List(context.Background())
			if err != nil || len(profiles) != 1 || s.Error() != "" {
				t.Fatal("save", s.Error(), err)
			}
			closeEditor()
			s, service, closeEditor = open()
			defer closeEditor()
			p, err := service.Get(context.Background(), profiles[0].ID)
			if err != nil || p.Kind != tc.kind || p.Database != profiles[0].Database {
				t.Fatal("restart", err)
			}
			s.OpenProfile(p)
			tester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, 900, 700) }, 900, 700)
			if err := tester.Click("测试连接"); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(30 * time.Second)
			for s.connectionTesting && time.Now().Before(deadline) {
				tester.Frame()
				time.Sleep(10 * time.Millisecond)
			}
			if s.connectionTesting || s.Error() != "" || !checked.Load() || manager.IsConnected(p.ID) {
				t.Fatal("isolated probe failed", s.Error())
			}
		})
	}
}
