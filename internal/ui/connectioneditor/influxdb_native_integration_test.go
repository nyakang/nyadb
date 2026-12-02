package connectioneditor

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/influxdb"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

type influx159Case struct {
	Name, Secret, Database string
	Config                 connections.InfluxDBConfig
}
type influx159Fixture struct {
	Cases            []influx159Case
	Fault, FluxFault influx159Case
	Evidence         string
}

func influx159Native(t *testing.T) influx159Fixture {
	t.Helper()
	if os.Getenv("NYADB_INFLUXDB_IT") != "1" {
		t.Skip("owned native InfluxDB fixture required")
	}
	raw, err := os.ReadFile(os.Getenv("NYADB_INFLUXDB_FIXTURE"))
	if err != nil {
		t.Fatal("owned fixture unavailable")
	}
	var f influx159Fixture
	if json.Unmarshal(raw, &f) != nil || len(f.Cases) != 6 || f.Evidence == "" {
		t.Fatal("invalid owned fixture")
	}
	return f
}
func influx159URI(t *testing.T, cfg influx159Case, language string) string {
	t.Helper()
	u, err := url.Parse(cfg.Config.Endpoint)
	if err != nil {
		t.Fatal("invalid owned endpoint")
	}
	u.Scheme, u.Path = "influxdb", cfg.Config.APIPath
	v, err := url.ParseQuery(cfg.Config.URLParams)
	if err != nil {
		t.Fatal("invalid owned parameters")
	}
	v.Set("language", language)
	v.Set("sslmode", cfg.Config.TLSMode)
	if cfg.Config.CAFile != "" {
		v.Set("ca_file", cfg.Config.CAFile)
	}
	if cfg.Config.ServerName != "" {
		v.Set("server_name", cfg.Config.ServerName)
	}
	if cfg.Config.Version == 2 {
		v.Set("version", "2")
		v.Set("org", cfg.Config.Organization)
		v.Set("token", cfg.Secret)
		if language == "flux" {
			v.Set("bucket", cfg.Config.Database)
		} else {
			v.Set("db", cfg.Database)
		}
	} else {
		v.Set("db", cfg.Database)
		if cfg.Config.Auth == "basic" {
			u.User = url.UserPassword(cfg.Config.Username, cfg.Secret)
		}
	}
	u.RawQuery = v.Encode()
	return u.String()
}
func influx159Wait(t *testing.T, tt *ui.Tester, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !ready() && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !ready() {
		t.Fatal("original editor operation did not settle")
	}
}
func influx159Write(t *testing.T, root, name string, value any) {
	t.Helper()
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if os.WriteFile(filepath.Join(root, name+".json"), raw, 0600) != nil {
		t.Fatal("cannot write native editor evidence")
	}
}

func TestInfluxDBNativeEditorURIStorageVaultProbeAndForms(t *testing.T) {
	f := influx159Native(t)
	defer i18n.SetLocaleFunc(nil)
	for _, cfg := range append(append([]influx159Case{}, f.Cases...), f.FluxFault) {
		languages := []string{"influxql"}
		if cfg.Config.Version == 2 {
			languages = append(languages, "flux")
		}
		for _, language := range languages {
			t.Run(cfg.Name+"-"+language, func(t *testing.T) {
				i18n.SetLocaleFunc(nil)
				path := filepath.Join(t.TempDir(), "config.sqlite")
				db, err := localdb.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { db.Close() }()
				service := connections.NewService(localdb.NewProfileStore(db))
				vault := &memoryCredentialVault{secrets: map[string]string{}}
				var probes atomic.Int32
				probe := func(ctx context.Context, p connections.Profile, secret string) error {
					// Unsaved connection tests use a temporary positive identity.
					if p.ID == 0 {
						p.ID = 159
					}
					s, err := influxdb.OpenSession(ctx, p, secret)
					if err != nil {
						return err
					}
					defer s.Close()
					meta, err := contract.Require[contract.MetadataProvider](s)
					if err != nil {
						return err
					}
					if _, err = meta.Browse(ctx, s.(*influxdb.Session).Namespace(p.Database)); err != nil {
						return err
					}
					probes.Add(1)
					return nil
				}
				s := New(Dependencies{Profiles: service, Vault: vault, TestConnection: probe})
				if err = s.ImportURI(influx159URI(t, cfg, language)); err != nil {
					t.Fatal("native URI import failed", err)
				}
				if probes.Load() != 0 {
					t.Fatal("URI import executed a request")
				}
				s.connectionSavePassword = cfg.Secret != ""
				tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, 900, 700) }, 900, 700)
				if err = tt.Click("测试连接"); err != nil {
					t.Fatal(err)
				}
				influx159Wait(t, tt, func() bool { return !s.Testing() })
				if s.Error() != "" || probes.Load() != 1 {
					t.Fatal("unsaved native probe failed", s.Error())
				}
				if err = tt.Click("保存连接"); err != nil {
					t.Fatal(err)
				}
				profiles, err := service.List(context.Background())
				if err != nil || len(profiles) != 1 || s.Error() != "" {
					t.Fatal("native editor save failed", s.Error(), err)
				}
				p := profiles[0]
				raw, _ := json.Marshal(p)
				if cfg.Secret != "" && strings.Contains(string(raw), cfg.Secret) {
					t.Fatal("native credential entered profile")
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
				p, err = service.Get(context.Background(), p.ID)
				if err != nil {
					t.Fatal(err)
				}
				s = New(Dependencies{Profiles: service, Vault: vault, TestConnection: probe})
				defer s.Close()
				s.OpenProfile(p)
				if s.connectionSecret != cfg.Secret || s.connectionSavePassword != (cfg.Secret != "") {
					t.Fatal("reopen lost separate credential")
				}
				tt = ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, 900, 700) }, 900, 700)
				for _, locale := range []string{"zh-Hans", "en"} {
					i18n.SetLocaleFunc(func() string { return locale })
					s.connectionSecret = cfg.Secret
					tt.Frame()
					if err = tt.Click(locales.Text("测试连接")); err != nil {
						t.Fatal(err)
					}
					influx159Wait(t, tt, func() bool { return !s.Testing() })
					if s.Error() != "" {
						t.Fatal("reopened native probe failed", s.Error())
					}
					s.connectionSecret = "example-masked-credential"
					for _, tab := range []string{"常规", "高级", "SSL"} {
						tt.Frame()
						if err = tt.Click(locales.Text(tab)); err != nil {
							t.Fatal(err)
						}
						tt.Frame()
						if tt.HasText("example-masked-credential") {
							t.Fatal("credential visible")
						}
						for _, label := range []string{"保存连接", "取消连接向导"} {
							assertQdrantControlVisible(t, tt, label, [2]int{900, 700})
						}
						if tab == "常规" {
							for _, label := range []string{"InfluxDB 服务器版本", "InfluxDB 查询语言", "InfluxDB 认证方式"} {
								assertQdrantControlVisible(t, tt, label, [2]int{900, 700})
							}
							if language == "flux" {
								assertQdrantControlVisible(t, tt, "InfluxDB bucket", [2]int{900, 700})
							} else if cfg.Config.Version == 2 {
								assertQdrantControlVisible(t, tt, "InfluxDB DBRP 数据库", [2]int{900, 700})
							}
						}
						file, err := os.Create(filepath.Join(f.Evidence, "editor159-"+cfg.Name+"-"+language+"-"+locale+"-"+tab+".png"))
						if err != nil {
							t.Fatal(err)
						}
						err = png.Encode(file, tt.Image())
						closeErr := file.Close()
						if err != nil || closeErr != nil {
							t.Fatal("native form capture failed")
						}
					}
				}
				i18n.SetLocaleFunc(nil)
				s.connectionSecret = cfg.Secret
				current, err := influxdb.OpenSession(context.Background(), p, cfg.Secret)
				if err != nil {
					t.Fatal(err)
				}
				defer current.Close()
				q, err := contract.Require[contract.QueryProvider](current)
				if err != nil {
					t.Fatal(err)
				}
				lease, err := q.ReserveQuery(159)
				if err != nil {
					t.Fatal(err)
				}
				defer lease.Release()
				query := `SELECT * FROM "cpu" ORDER BY time`
				if language == "flux" {
					query = `from(bucket:"original152") |> range(start:0) |> filter(fn:(r)=>r._measurement=="cpu")`
				}
				result, err := lease.Execute(context.Background(), p.Database, query)
				if err != nil {
					t.Fatal("saved editor profile native query failed", err)
				}
				influx159Write(t, f.Evidence, "editor159-"+cfg.Name+"-"+language, map[string]any{"profile": p, "native_probes": probes.Load(), "separate_vault": true, "reopened": true, "result": result})
			})
		}
	}
}

func TestInfluxDBNativeEditorCancelledModeProbeRetainsOriginal(t *testing.T) {
	f := influx159Native(t)
	for _, cfg := range []influx159Case{f.Fault, f.FluxFault} {
		t.Run(cfg.Name, func(t *testing.T) {
			s := New(Dependencies{})
			defer s.Close()
			language := "influxql"
			if cfg.Config.Version == 2 {
				language = "flux"
			}
			if err := s.ImportURI(influx159URI(t, cfg, language)); err != nil {
				t.Fatal(err)
			}
			original := s.connectionDraft
			started := make(chan connections.Profile, 1)
			finished := make(chan struct{})
			released := make(chan struct{})
			s.connectionTester = func(ctx context.Context, p connections.Profile, secret string) error {
				defer close(finished)
				p.ID = 159
				session, err := influxdb.OpenSession(ctx, p, secret)
				if err != nil {
					return err
				}
				defer session.Close()
				started <- p
				<-ctx.Done()
				<-released
				return errors.New("cancelled original " + secret)
			}
			tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, 900, 700) }, 900, 700)
			if err := tt.Click("测试连接"); err != nil {
				t.Fatal(err)
			}
			var captured connections.Profile
			select {
			case captured = <-started:
			case <-time.After(20 * time.Second):
				t.Fatal("native probe never opened")
			}
			if cfg.Config.Version == 1 {
				s.setInfluxDBVersion(2)
			} else {
				s.setInfluxDBLanguage("influxql")
			}
			if s.Testing() || s.connectionTestResults != nil || captured.InfluxDBOptions != original.InfluxDBOptions || captured.Database != original.Database {
				t.Fatal("mode transition retained or retargeted old probe")
			}
			close(released)
			select {
			case <-finished:
			case <-time.After(20 * time.Second):
				t.Fatal("cancelled native probe did not close")
			}
			tt.Frame()
			if s.Error() != "" || s.connectionTestMessage != "" {
				t.Fatal("late original result escaped its mode")
			}
			influx159Write(t, f.Evidence, "editor159-cancel-"+cfg.Name, map[string]any{"original": original, "captured": captured, "next": s.connectionDraft, "native_opened": true, "native_closed": true, "late_result_discarded": true})
		})
	}
}
