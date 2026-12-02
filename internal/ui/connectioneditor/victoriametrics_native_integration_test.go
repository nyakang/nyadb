package connectioneditor

import (
	"context"
	"encoding/json"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/victoriametrics"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestVictoriaMetricsNativeEditorURIStorageVaultProbeAndLocalizedForms(t *testing.T) {
	if os.Getenv("NYADB_VICTORIAMETRICS_IT") != "1" {
		t.Skip("requires owned native VictoriaMetrics")
	}
	secret := os.Getenv("NYADB_VM_PASSWORD")
	defer i18n.SetLocaleFunc(nil)
	for _, transport := range []string{"HTTP", "TLS"} {
		t.Run(transport, func(t *testing.T) {
			i18n.SetLocaleFunc(nil)
			endpoint := os.Getenv("NYADB_VM_ENDPOINT")
			options := url.Values{"lookback": {"7d"}, "sslmode": {"disable"}}
			apiPath := "/prometheus"
			if transport == "TLS" {
				endpoint = os.Getenv("NYADB_VM_TLS_ENDPOINT")
				apiPath = "/owned/prometheus"
				options.Set("sslmode", "verify-full")
				options.Set("ca_file", os.Getenv("NYADB_VM_CA"))
				options.Set("server_name", "vm.native")
			}
			u, err := url.Parse(endpoint)
			if err != nil || u.Host == "" || secret == "" {
				t.Fatal("incomplete native fixture")
			}
			u.Scheme, u.User, u.Path, u.RawQuery = "victoriametrics", url.UserPassword("fixture", secret), apiPath, options.Encode()
			path := filepath.Join(t.TempDir(), "config.sqlite")
			db, err := localdb.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { db.Close() }()
			service := connections.NewService(localdb.NewProfileStore(db))
			vault := &memoryCredentialVault{secrets: map[string]string{}}
			var closed atomic.Int32
			probe := func(ctx context.Context, p connections.Profile, secret string) error {
				cfg, err := connections.VictoriaMetricsProfileConfig(p)
				if err != nil {
					return err
				}
				client, err := victoriametrics.Open(ctx, cfg, secret)
				if err != nil {
					return err
				}
				client.Close()
				closed.Add(1)
				return nil
			}
			s := New(Dependencies{Profiles: service, Vault: vault, TestConnection: probe})
			if err = s.ImportURI(u.String()); err != nil {
				t.Fatal("public URI import failed", err)
			}
			s.connectionSavePassword = true
			s.Save()
			profiles, err := service.List(context.Background())
			if err != nil || len(profiles) != 1 || s.Error() != "" {
				t.Fatal("native editor save failed", s.Error(), err)
			}
			p := profiles[0]
			public, _ := json.Marshal(p)
			if strings.Contains(string(public), secret) {
				t.Fatal("native token entered profile")
			}
			s.Close()
			if err = db.Close(); err != nil {
				t.Fatal(err)
			}
			db, err = localdb.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			service = connections.NewService(localdb.NewProfileStore(db))
			reopened, err := service.Get(context.Background(), p.ID)
			if err != nil || reopened.VictoriaMetricsOptions != p.VictoriaMetricsOptions || reopened.Username != p.Username || reopened.Database != p.Database {
				t.Fatal("restart lost original scope", err)
			}
			s = New(Dependencies{Profiles: service, Vault: vault, TestConnection: probe})
			defer s.Close()
			s.OpenProfile(reopened)
			if s.connectionSecret != secret || !s.connectionSavePassword {
				t.Fatal("restart lost separate native token")
			}
			formWidth, formHeight := 900, 700
			tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, float32(formWidth), float32(formHeight)) }, formWidth, formHeight)
			if err = tt.Click("测试连接"); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(30 * time.Second)
			for s.connectionTesting && time.Now().Before(deadline) {
				tt.Frame()
				time.Sleep(5 * time.Millisecond)
			}
			if s.connectionTesting || s.Error() != "" || closed.Load() != 1 {
				t.Fatal("original native probe did not close", s.Error())
			}
			// Capture masked illustrative input, never the real fixture credential.
			s.connectionSecret = "example-masked-password"
			for _, language := range []string{"zh-Hans", "en"} {
				i18n.SetLocaleFunc(func() string { return language })
				s.connectionSecret = secret
				tt.Frame()
				if err = tt.Click(locales.Text("测试连接")); err != nil {
					t.Fatal(err)
				}
				deadline = time.Now().Add(30 * time.Second)
				for s.connectionTesting && time.Now().Before(deadline) {
					tt.Frame()
					time.Sleep(5 * time.Millisecond)
				}
				if s.connectionTesting || s.Error() != "" {
					t.Fatal("localized native probe failed", s.Error())
				}
				s.connectionSecret = "example-masked-password"
				for _, tab := range []string{"常规", "高级", "SSL"} {
					tt.Frame()
					if err = tt.Click(locales.Text(tab)); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
					if tt.HasText("example-masked-password") {
						t.Fatal("token visible in native form")
					}
					for _, name := range []string{"保存连接", "取消连接向导"} {
						assertQdrantControlVisible(t, tt, name, [2]int{900, 700})
					}
					if tab == "常规" {
						for _, name := range []string{"VictoriaMetrics API 路径", "VictoriaMetrics 回看窗口", "VictoriaMetrics 认证方式", "VictoriaMetrics 密码"} {
							assertQdrantControlVisible(t, tt, name, [2]int{900, 700})
						}
					}
					for _, size := range [][2]int{{900, 700}, {720, 520}} {
						formWidth, formHeight = size[0], size[1]
						tt.SetSize(formWidth, formHeight)
						capture := tt
						capture.Frame()
						for _, control := range []string{"保存连接", "取消连接向导"} {
							assertQdrantControlVisible(t, capture, control, size)
						}
						if capture.HasText("example-masked-password") {
							t.Fatal("password exposed")
						}
						file, err := os.Create(filepath.Join(os.Getenv("NYADB_VM_EVIDENCE"), "native145-editor-"+transport+"-"+language+"-"+tab+"-"+strconv.Itoa(size[0])+".png"))
						if err != nil {
							t.Fatal(err)
						}
						err = png.Encode(file, capture.Image())
						closeErr := file.Close()
						if err != nil || closeErr != nil {
							t.Fatal("form evidence failed")
						}
					}
					formWidth, formHeight = 900, 700
					tt.SetSize(formWidth, formHeight)
				}
			}
			raw, err := json.Marshal(map[string]any{"profile": reopened, "transport": transport, "native_probes": closed.Load(), "vault_loaded_after_restart": true, "secret_separate": true, "public_editor": true, "headless": true})
			if err != nil || strings.Contains(string(raw), secret) {
				t.Fatal("editor evidence leaked credential")
			}
			if err = os.WriteFile(filepath.Join(os.Getenv("NYADB_VM_EVIDENCE"), "native145-editor-"+transport+".json"), raw, 0600); err != nil {
				t.Fatal(err)
			}

		})
	}
}
