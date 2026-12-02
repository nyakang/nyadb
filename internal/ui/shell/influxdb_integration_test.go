package shell

import (
	"context"
	"encoding/json"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/navigation"
)

type influxShell159Case struct {
	Name, Secret, Database string
	Config                 connections.InfluxDBConfig
}
type influxShell159Fixture struct {
	Cases            []influxShell159Case
	Fault, FluxFault influxShell159Case
	Evidence         string
}

func influxShell159Native(t *testing.T) influxShell159Fixture {
	t.Helper()
	if os.Getenv("NYADB_INFLUXDB_IT") != "1" {
		t.Skip("owned native InfluxDB fixture required")
	}
	raw, err := os.ReadFile(os.Getenv("NYADB_INFLUXDB_FIXTURE"))
	if err != nil {
		t.Fatal("owned fixture unavailable")
	}
	var f influxShell159Fixture
	if json.Unmarshal(raw, &f) != nil || len(f.Cases) != 6 || f.Evidence == "" {
		t.Fatal("invalid owned fixture")
	}
	return f
}
func influxShell159URI(t *testing.T, cfg influxShell159Case, language string) string {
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

func TestInfluxDBNativePublicChooserStorageGridAndRecovery(t *testing.T) {
	f := influxShell159Native(t)
	for _, cfg := range []influxShell159Case{f.Fault, f.FluxFault} {
		languages := []string{"influxql"}
		if cfg.Config.Version == 2 {
			languages = append(languages, "flux")
		}
		for _, language := range languages {
			t.Run(cfg.Name+"-"+language, func(t *testing.T) {
				ctx := context.Background()
				var err error
				uri := influxShell159URI(t, cfg, language)
				path := filepath.Join(t.TempDir(), "config.sqlite")
				db, err := localdb.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { db.Close() }()
				profiles := connections.NewService(localdb.NewProfileStore(db))
				s := NewWithProfiles(profiles)
				defer func() { s.CloseMySQLSessions() }()
				vault := &memoryCredentialVault{secrets: map[string]string{}}
				s.SetCredentialVault(vault)
				var services ui.Services
				tt := ui.NewTester(func(c *ui.Context) { services = c.Services(); s.View(c) }, 1280, 800)
				wait := func(done func() bool) {
					t.Helper()
					until := time.Now().Add(45 * time.Second)
					for !done() && time.Now().Before(until) {
						tt.Frame()
						time.Sleep(2 * time.Millisecond)
					}
					tt.Frame()
					if !done() {
						t.Fatal("public request did not settle")
					}
				}
				click := func(label string) {
					t.Helper()
					if err := tt.Click(label); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
				}
				s.openConnectionDialog()
				tt.Frame()
				click("搜索连接类型")
				tt.Type("InfluxDB")
				tt.Frame()
				click("选择 InfluxDB")
				click("下一步")
				if s.connectionEditor.Draft().Kind != connections.InfluxDB {
					t.Fatal("chooser lost product")
				}
				if err = s.connectionEditor.ImportURI(uri); err != nil {
					t.Fatal(err)
				}
				s.connectionStep = 1
				s.updateConnectionWindowTitle()
				tt.Frame()
				click("保存凭据")
				click("测试连接")
				wait(func() bool { return !s.connectionEditor.Testing() })
				if s.connectionEditor.Error() != "" {
					t.Fatal(s.connectionEditor.Error())
				}
				click("保存连接")
				list, err := profiles.List(ctx)
				if err != nil || len(list) != 1 {
					t.Fatal("save failed", err)
				}
				p := list[0]
				if p.Kind != connections.InfluxDB || s.runtime.IsConnected(p.ID) {
					t.Fatal("save published session")
				}
				s.CloseMySQLSessions()
				if err = db.Close(); err != nil {
					t.Fatal(err)
				}
				db, err = localdb.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				s = NewWithProfiles(connections.NewService(localdb.NewProfileStore(db)))
				s.SetCredentialVault(vault)
				tt = ui.NewTester(func(c *ui.Context) { services = c.Services(); s.View(c) }, 1280, 800)
				s.selectProfileByName(p.Name)
				tt.Frame()
				if !tt.HasText("InfluxDB 会话 Token") && !tt.HasText("InfluxDB 会话密码") {
					t.Fatal("session token form missing")
				}
				click("连接所选数据库")
				wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
				w := s.sessions.Current()
				if w.Status != "已连接" {
					t.Fatal(w.Error)
				}
				n := contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database}
				if w.Namespaces[p.Database] != n {
					t.Fatal("namespace changed")
				}
				s.submitNavigation(services, navigation.DatabaseNode(p.ID, p.Database))
				wait(func() bool { return w.Pending == "" && w.Cache[p.Database] != nil })
				categories := s.navigation.Children(navigation.DatabaseNode(p.ID, p.Database).Key())
				if len(categories) != 2 || navigation.Parse(categories[0]).Category != "表" || navigation.Parse(categories[1]).Category != "查询" {
					t.Fatal("unsupported native category exposed", categories)
				}
				var data, definition *tab
				if language == "influxql" {
					node := navigation.Node{Kind: "object", ProfileID: p.ID, Database: p.Database, Category: "表", Object: "cpu"}
					s.submitNavigation(services, node)
					data = s.currentTab()
					if data.data == nil || data.data.Object() != n.Object("table", "cpu") {
						t.Fatal("qualified grid missing")
					}
					wait(func() bool { return !data.data.Busy() })
					if data.data.Error() != "" || data.data.Page() == nil || len(data.data.Page().Rows) == 0 {
						t.Fatal("public native grid", data.data.Error())
					}
					s.submitNavigation(services, node)
					if s.currentTab() != data {
						t.Fatal("duplicate data document")
					}
					s.openMySQLStructure(services, p.Database, "cpu")
					definition = s.currentTab()
					if definition.object == nil || definition.object.Object() != data.data.Object() {
						t.Fatal("structure identity changed")
					}
					wait(func() bool { return !definition.object.Loading() })
					if definition.object.Error() != "" || tt.HasText("外键") || tt.HasText("默认值") || tt.HasText("自增") || tt.HasText("SQL NULL / 未设置") {
						t.Fatal("native read-only structure", definition.object.Error())
					}
				}
				s.openQuery()
				query := s.currentTab()
				if query.query == nil || query.query.Namespace() != n {
					t.Fatal("native query scope", query.query)
				}
				source := `SELECT * FROM "cpu" ORDER BY time`
				label := "InfluxQL"
				if language == "flux" {
					label = "Flux"
					source = `from(bucket:"original152") |> range(start:0) |> filter(fn:(r)=>r._measurement=="cpu")`
				}
				query.query.Editor.Buffer.Set(source)
				tt.Frame()
				if language == "flux" {
					click("运行完整或选中 Flux 脚本")
				} else {
					click("运行当前或选中 " + label)
				}
				wait(func() bool { return !query.query.Loading() })
				if query.query.Error() != "" || query.query.Result() == nil || len(query.query.Result().Sets) == 0 {
					t.Fatal("public native SQL", query.query.Error())
				}
				result := *query.query.Result()
				if tt.HasText("格式化 SQL") || tt.HasText("EXPLAIN") {
					t.Fatal("unaccepted SQL tools exposed")
				}
				defer i18n.SetLocaleFunc(nil)
				for _, lang := range []string{"zh-Hans", "en"} {
					i18n.SetLocaleFunc(func() string { return lang })
					for _, frame := range []struct {
						name string
						tab  *tab
					}{{"grid", data}, {"structure", definition}, {"query", query}} {
						if frame.tab == nil {
							continue
						}
						s.selectTab(frame.tab.id)
						tt.Frame()
						for _, size := range [][2]int{{1280, 800}, {720, 520}} {
							tt.SetSize(size[0], size[1])
							tt.Frame()
							name := "public159-shell-" + cfg.Name + "-" + language + "-" + lang + "-" + frame.name
							if size[0] == 720 {
								name += "-720"
							} else {
								name += "-1280"
							}
							file, err := os.Create(filepath.Join(f.Evidence, name+".png"))
							if err != nil {
								t.Fatal(err)
							}
							err = png.Encode(file, tt.Image())
							closeErr := file.Close()
							if err != nil || closeErr != nil {
								t.Fatal("capture failed")
							}
						}
					}
				}
				i18n.SetLocaleFunc(nil)
				tt.SetSize(1280, 800)
				s.selectTab(query.id)
				tt.Frame()
				unsent := source + "\n"
				query.query.Editor.Buffer.Set(unsent)
				tt.Frame()
				if err = tt.RightClick(p.Name); err != nil {
					t.Fatal(err)
				}
				if err = tt.ChooseMenuItem("关闭连接"); err != nil {
					t.Fatal("native profile menu cannot disconnect", err)
				}
				tt.Frame()
				if !query.query.NeedsRecovery() || query.query.Editor.Buffer.String() != unsent || data != nil && data.data.Page() != nil {
					t.Fatal("disconnect lost original text or cleanup")
				}
				click("恢复原连接")
				wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
				click("建立新物理会话（不执行现有 " + label + "）")
				wait(func() bool { return !query.query.NeedsRecovery() })
				if query.query.Loading() || query.query.Editor.Buffer.String() != unsent || strings.Contains(query.query.Error(), "must-not-replay151") {
					t.Fatal("recovery executed text")
				}
				// The retained result must still be the original request; recovery did not submit.
				current := query.query.Result()
				if current != nil && current.NativeJSON != result.NativeJSON {
					t.Fatal("recovery replaced original result")
				}
				body, _ := json.Marshal(map[string]any{"namespace": n, "result": result, "public_entry": true, "restart_with_vault": true, "data_reused": true, "scoped_reads_disposed": true, "explicit_recovery_no_replay": true})
				if err = os.WriteFile(filepath.Join(f.Evidence, "public159-shell-"+cfg.Name+"-"+language+".json"), body, 0600); err != nil {
					t.Fatal(err)
				}

			})
		}
	}
}
