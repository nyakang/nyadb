package connectioneditor

import (
	"context"
	"encoding/json"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/influxdb3"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestInfluxDB3NativeEditorURIStorageVaultProbeAndLocalizedForms(t *testing.T) {
	if os.Getenv("NYADB_INFLUXDB3_IT") != "1" {
		t.Skip("requires owned native InfluxDB3")
	}
	defer i18n.SetLocaleFunc(nil)
	for _, transport := range []string{"HTTP", "TLS", "PREFIX"} {
		t.Run(transport, func(t *testing.T) {
			secret := os.Getenv("NYADB_INFLUX3_HTTP_TOKEN")
			i18n.SetLocaleFunc(nil)
			endpoint := os.Getenv("NYADB_INFLUX3_HTTP_ENDPOINT")
			options := url.Values{"auth": {"token"}, "sslmode": {"disable"}}
			if transport == "TLS" {
				secret = os.Getenv("NYADB_INFLUX3_TLS_TOKEN")
				endpoint = os.Getenv("NYADB_INFLUX3_" + transport + "_ENDPOINT")
				options.Set("sslmode", "verify-full")
				options.Set("ca_file", os.Getenv("NYADB_INFLUX3_CA"))
				options.Set("server_name", "influx.native")
			}
			if transport == "PREFIX" {
				endpoint = os.Getenv("NYADB_INFLUX3_FAULT_ENDPOINT")
			}
			options.Set("database", "original146")
			u, err := url.Parse(endpoint)
			if err != nil || u.Host == "" || secret == "" {
				t.Fatal("incomplete native fixture")
			}
			u.Scheme, u.User, u.Path, u.RawQuery = "influxdb3", url.UserPassword("", secret), "", options.Encode()
			if transport == "PREFIX" {
				u.Path = "/owned/influx"
				options.Set("trace", "editor151")
				u.RawQuery = options.Encode()
			}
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
				cfg, err := connections.InfluxDB3ProfileConfig(p)
				if err != nil {
					return err
				}
				client, _, err := influxdb3.Open(ctx, cfg, secret)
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
			if err != nil || reopened.InfluxDB3Options != p.InfluxDB3Options || reopened.Username != p.Username || reopened.Database != p.Database {
				t.Fatal("restart lost original scope", err)
			}
			s = New(Dependencies{Profiles: service, Vault: vault, TestConnection: probe})
			defer s.Close()
			s.OpenProfile(reopened)
			if s.connectionSecret != secret || !s.connectionSavePassword {
				t.Fatal("restart lost separate native token")
			}
			tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, 900, 700) }, 900, 700)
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
			s.connectionSecret = "example-masked-token"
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
				s.connectionSecret = "example-masked-token"
				for _, tab := range []string{"常规", "高级", "SSL"} {
					tt.Frame()
					if err = tt.Click(locales.Text(tab)); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
					if language == "en" && tab == "高级" && tt.HasText("API 路径：") {
						t.Fatal("untranslated API path")
					}
					if tt.HasText("example-masked-token") {
						t.Fatal("token visible in native form")
					}
					for _, name := range []string{"保存连接", "取消连接向导"} {
						assertQdrantControlVisible(t, tt, name, [2]int{900, 700})
					}
					if tab == "常规" {
						for _, name := range []string{"InfluxDB3 认证方式", "InfluxDB3 Token"} {
							assertQdrantControlVisible(t, tt, name, [2]int{900, 700})
						}
					}
					file, err := os.Create(filepath.Join(os.Getenv("NYADB_INFLUX3_EVIDENCE"), "native151-editor-"+transport+"-"+language+"-"+tab+".png"))
					if err != nil {
						t.Fatal(err)
					}
					err = png.Encode(file, tt.Image())
					closeErr := file.Close()
					if err != nil || closeErr != nil {
						t.Fatal("form evidence failed")
					}
				}
			}
			body, _ := json.Marshal(map[string]any{"transport": transport, "profile": reopened, "separate_vault": true, "restart_preserved": true, "native_probes": closed.Load(), "probe_closed": true})
			if err = os.WriteFile(filepath.Join(os.Getenv("NYADB_INFLUX3_EVIDENCE"), "native151-editor-"+strings.ToLower(transport)+".json"), body, 0600); err != nil {
				t.Fatal(err)
			}
		})
	}
}
