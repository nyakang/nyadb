package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	influxsvc "github.com/nyakang/nyadb/internal/services/influxdb"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/navigation"
	"github.com/nyakang/nyadb/locales"
)

func TestInfluxDBNativePublicDatabaseCreateOriginalReceipt(t *testing.T) {
	f := influxShell159Native(t)
	for _, mode := range []string{"v1", "v2-influxql", "v2-flux", "loss"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			cfg := f.Fault
			language := "influxql"
			if strings.HasPrefix(mode, "v2") {
				cfg = f.FluxFault
			}
			if mode == "v2-flux" {
				language = "flux"
			}
			imported, err := connections.ParseURI(influxShell159URI(t, cfg, language))
			if err != nil {
				t.Fatal(err)
			}
			db, err := localdb.Open(filepath.Join(t.TempDir(), "profiles.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			profiles := connections.NewService(localdb.NewProfileStore(db))
			imported.Profile.Name = "Influx create161 " + mode
			p, err := profiles.Create(ctx, imported.Profile)
			if err != nil {
				t.Fatal(err)
			}
			s := NewWithProfiles(profiles)
			defer s.CloseMySQLSessions()
			vault := &memoryCredentialVault{secrets: map[string]string{}}
			s.SetCredentialVault(vault)
			if err = vault.Set(p.ID, "", imported.Password); err != nil {
				t.Fatal(err)
			}
			var services ui.Services
			tt := ui.NewTester(func(c *ui.Context) { services = c.Services(); s.View(c) }, 1280, 800)
			wait := func(done func() bool) {
				t.Helper()
				until := time.Now().Add(60 * time.Second)
				for !done() && time.Now().Before(until) {
					tt.Frame()
					time.Sleep(2 * time.Millisecond)
				}
				tt.Frame()
				if !done() {
					t.Fatal("public create did not settle")
				}
			}
			click := func(label string) {
				t.Helper()
				if err := tt.Click(locales.Text(label)); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			capture := func(stage string) {
				t.Helper()
				defer i18n.SetLocaleFunc(nil)
				for _, lang := range []string{"zh-Hans", "en"} {
					i18n.SetLocaleFunc(func() string { return lang })
					for _, size := range [][2]int{{1280, 800}, {720, 520}} {
						tt.SetSize(size[0], size[1])
						tt.Frame()
						image := tt.Image()
						name := "create161-public-" + mode + "-" + stage + "-" + lang
						if size[0] == 720 {
							name += "-720"
						}
						file, err := os.Create(filepath.Join(f.Evidence, name+".png"))
						if err != nil {
							t.Fatal(err)
						}
						if err = png.Encode(file, image); err != nil {
							t.Fatal(err)
						}
						file.Close()
					}
				}
				i18n.SetLocaleFunc(nil)
				tt.SetSize(1280, 800)
				tt.Frame()
			}
			s.selectProfileByName(p.Name)
			tt.Frame()
			click("连接所选数据库")
			wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
			if !s.runtime.IsConnected(p.ID) {
				t.Fatal(s.sessions.Current().Error)
			}
			s.submitNavigation(services, navigation.DatabaseNode(p.ID, p.Database))
			wait(func() bool {
				return s.sessions.Current().Pending == "" && s.sessions.Current().Cache[p.Database] != nil
			})
			s.openQuery()
			qtab := s.currentTab()
			q := qtab.query
			source := `SELECT * FROM "cpu" ORDER BY time`
			if language == "flux" {
				source = `from(bucket:"original152") |> range(start:0) |> filter(fn:(r)=>r._measurement=="cpu")`
			}
			q.Editor.Buffer.Set(source)
			tt.Frame()
			client, _, err := influxsvc.Open(ctx, cfg.Config, cfg.Secret)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			name := "create161_public_" + mode
			if mode == "loss" {
				name = "create161_public_loss"
			}
			quote := func(s string) string { return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"` }
			exists := func() bool {
				t.Helper()
				result, _, err := client.InfluxQL(ctx, "", "SHOW DATABASES")
				if err != nil {
					t.Fatal(err)
				}
				for _, statement := range result.Statements {
					for _, series := range statement.Series {
						for _, row := range series.Values {
							var value string
							if json.Unmarshal(row[0], &value) == nil && value == name {
								return true
							}
						}
					}
				}
				return false
			}
			w := s.objectWorkspace
			open := func() {
				t.Helper()
				if err := tt.RightClick(p.Name); err != nil {
					t.Fatal(err)
				}
				if err := tt.ChooseMenuItem(locales.Text("新建数据库")); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if !w.DatabaseCreateDialogOpen() {
					t.Fatal("native create menu missing")
				}
				setTestInput(t, tt, "数据库名称", name)
				click("重新读取数据库")
				wait(func() bool { return !w.DatabaseCreatePending() })
				if w.DatabaseCreateError() != "" {
					t.Fatal(w.DatabaseCreateError())
				}
			}
			open()
			capture("preview")
			click("关闭")
			if exists() {
				t.Fatal("preview executed creation")
			}
			open()
			gen := s.runtime.Generation(p.ID)
			if err := tt.Click(locales.Text("确认创建数据库")); err != nil {
				t.Fatal(err)
			}
			// Park an in-flight result on its original profile. Consume it only after returning.
			active := s.activeTab
			s.activeTab = 0
			s.selectedProfileID = p.ID + 10000
			s.sessions.Activate(p.ID + 10000)
			if cfg.Config.Version == 1 {
				until := time.Now().Add(30 * time.Second)
				for !exists() && time.Now().Before(until) {
					time.Sleep(5 * time.Millisecond)
				}
				if !exists() {
					t.Fatal("original creation missing")
				}
			}
			wait(func() bool {
				_, err := os.Stat(filepath.Join(f.Evidence, "public-create161-started-"+name+".json"))
				return err == nil
			})
			if err := os.WriteFile(filepath.Join(f.Evidence, "public-create161-release-"+name), []byte("release original reply"), 0600); err != nil {
				t.Fatal(err)
			}
			wait(func() bool {
				_, err := os.Stat(filepath.Join(f.Evidence, "public-create161-replied-"+name+".json"))
				return err == nil
			})
			tt.Frame()
			if !w.DatabaseCreatePending() || w.DatabaseCreateOriginalOutcome() != nil {
				t.Fatal("parked receipt consumed")
			}
			s.activeTab = active
			s.selectedProfileID = p.ID
			s.sessions.Activate(p.ID)
			wait(func() bool { return !w.DatabaseCreatePending() })
			out := w.DatabaseCreateOriginalOutcome()
			if out == nil || out.Receipt == nil || !out.Receipt.Original.NameOnly || out.Receipt.Original.Target.Generation != gen || out.Receipt.Original.Target.Namespace != s.runtime.Namespace(p.ID, name) {
				t.Fatal("original create scope missing")
			}
			if mode == "v1" {
				if !out.Verified || out.Error != nil || out.State != "committed" || out.Actual == nil || out.Actual.NativeID != "" || out.Actual.DDL != "" {
					t.Fatal("name-only native acknowledgement rejected", out.Error)
				}
				wait(func() bool { return slices.Contains(s.sessions.Current().Databases, name) })
			} else if mode == "loss" {
				if out.Verified || out.State != "uncertain" || out.Error == nil {
					t.Fatal("unknown create lost")
				}
			} else if out.Verified || out.State != "not_executed" || out.Error == nil || exists() {
				t.Fatal("V2 rejected create misrepresented")
			}
			if s.currentTab().id != qtab.id || q.Editor.Buffer.String() != source {
				t.Fatal("create changed unrelated query")
			}
			files := make(chan string, 1)
			s.SetEngineFiles(func(string) (string, error) { return "create-receipt.json", nil }, func(_ string, write func(io.Writer) error) error {
				var b bytes.Buffer
				err := write(&b)
				files <- b.String()
				return err
			})
			capture("receipt")
			click("复制完整回执")
			var copied struct {
				Kind    string
				Receipt contract.DatabaseCreateReceipt
			}
			if json.Unmarshal([]byte(tt.Clipboard()), &copied) != nil || copied.Kind != "database-create-original-receipt" || !reflect.DeepEqual(copied.Receipt, *out.Receipt) {
				t.Fatal("clipboard lost complete receipt")
			}
			click("导出完整回执")
			select {
			case saved := <-files:
				if saved != tt.Clipboard() {
					t.Fatal("export differs")
				}
			case <-time.After(10 * time.Second):
				t.Fatal("export did not settle")
			}
			if cfg.Config.Version == 1 {
				if _, _, err := client.InfluxQL(ctx, "", "DROP DATABASE "+quote(name)); err != nil {
					t.Fatal(err)
				}
			}
			s.disconnectMySQLProfile(p.ID)
			tt.Frame()
			if !reflect.DeepEqual(out, w.DatabaseCreateOriginalOutcome()) {
				t.Fatal("disconnect lost original receipt")
			}
			click("连接所选数据库")
			wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
			if !s.runtime.IsConnected(p.ID) || s.runtime.Generation(p.ID) == gen {
				t.Fatal("original recovery failed")
			}
			click("重新读取数据库")
			wait(func() bool { return !w.DatabaseCreatePending() })
			click("确认创建数据库")
			if exists() || w.DatabaseCreatePending() || !reflect.DeepEqual(out, w.DatabaseCreateOriginalOutcome()) {
				t.Fatal("recovery replayed/replaced original receipt")
			}
			capture("recovered")
			click("关闭")
			if w.DatabaseCreateDialogOpen() || w.DatabaseCreateOriginalOutcome() != nil {
				t.Fatal("closed document retained state")
			}
			if q.Editor.Buffer.String() != source {
				t.Fatal("recovery changed original query text")
			}
			if q.NeedsRecovery() {
				kind := "InfluxQL"
				if language == "flux" {
					kind = "Flux"
				}
				click("建立新物理会话（不执行现有 " + kind + "）")
				wait(func() bool { return !q.NeedsRecovery() })
				if q.Loading() || q.Result() != nil {
					t.Fatal("recovery executed unsent SQL")
				}
			}
			label := "运行当前或选中 InfluxQL"
			if language == "flux" {
				label = "运行完整或选中 Flux 脚本"
			}
			click(label)
			wait(func() bool { return !q.Loading() })
			if q.Error() != "" || q.Result() == nil {
				t.Fatal("query language changed", q.Error())
			}
			raw, err := json.MarshalIndent(map[string]any{"mode": mode, "name": name, "language": language, "outcome": out, "parked_retained": true, "preview_cancelled": true, "original_export": copied.Receipt, "recovery_no_replay": true, "query": q.Result()}, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(f.Evidence, "create161-public-"+mode+".json"), raw, 0600); err != nil {
				t.Fatal(err)
			}
		})
	}
}
