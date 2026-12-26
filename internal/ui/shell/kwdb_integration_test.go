package shell

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/ui/navigation"
	"github.com/nyakang/nyadb/locales"
)

func TestKWDBPublicChooserGridSQLAndExplicitRecoveryFixture(t *testing.T) {
	if os.Getenv("NYADB_KWDB_IT") != "1" {
		t.Skip("requires a disposable KWDB fixture")
	}
	port, err := strconv.ParseUint(os.Getenv("NYADB_KWDB_PORT"), 10, 16)
	if err != nil || port < 1024 {
		t.Fatal("explicit loopback fixture port required")
	}
	p, err := connections.Defaults(connections.KWDB)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port = 186, "KWDB control", "127.0.0.1", uint16(port)
	secret := os.Getenv("NYADB_KWDB_PASSWORD")
	// Keep an independent connection for checking committed values and
	// removing only the schema owned by this test after UI disconnection.
	control := dbruntime.New()
	dbruntime.RegisterBuiltins(control, nil)
	t.Cleanup(func() { _ = control.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	session, err := control.ConnectSession(ctx, p, secret)
	if err != nil {
		t.Fatal(err)
	}
	provider, err := contract.Require[contract.QueryProvider](session)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := provider.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lease.Release)
	run := func(t *testing.T, statement string) contract.SQLResult {
		t.Helper()
		result, err := lease.Execute(ctx, "public", statement)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	version := run(t, "SELECT version()")
	if len(version.Rows) != 1 || len(version.Rows[0]) != 1 || !strings.HasPrefix(version.Rows[0][0], "KaiwuDB ") {
		t.Fatal("fixture did not identify itself as KaiwuDB")
	}
	for _, language := range []string{"zh-Hans", "en"} {
		t.Run(language, func(t *testing.T) {
			i18n.SetLocaleFunc(func() string { return language })
			t.Cleanup(func() { i18n.SetLocaleFunc(nil) })
			schema := "nyadb_kwdb_ui_" + strconv.FormatInt(time.Now().UnixNano(), 36)
			run(t, "CREATE SCHEMA "+schema)
			t.Cleanup(func() {
				cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
				defer stop()
				if _, err := lease.Execute(cleanup, "public", "DROP SCHEMA "+schema+" CASCADE"); err != nil {
					t.Error("KWDB fixture cleanup", err)
				}
			})
			table := schema + ".records"
			run(t, "CREATE TABLE "+table+" (id INT PRIMARY KEY, note STRING, amount DECIMAL(20,4))")
			run(t, "INSERT INTO "+table+" VALUES (1,'before',9007199254740993.1250),(2,'second',NULL)")

			s, _, profiles, _ := profileTestState(t)
			s.SetCredentialVault(&memoryCredentialVault{secrets: map[string]string{}})
			s.SetConnectionWindowHost(func() {}, func() {})
			s.openConnectionDialog()
			ct := ui.NewTester(s.ConnectionWindowView, 900, 700)
			capture := func(tt *ui.Tester, name string) {
				t.Helper()
				if out := os.Getenv("NYADB_KWDB_VISUAL_DIR"); out != "" {
					if err := os.MkdirAll(out, 0700); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
					writeDomainCapture(t, out, language+"-kwdb-"+name, tt)
				}
			}
			click := func(tt *ui.Tester, label string) {
				t.Helper()
				if err := tt.Click(locales.Text(label)); err != nil {
					t.Fatal(err)
				}
			}
			wait := func(tt *ui.Tester, ready func() bool) {
				t.Helper()
				deadline := time.Now().Add(20 * time.Second)
				for !ready() && time.Now().Before(deadline) {
					tt.Frame()
					time.Sleep(3 * time.Millisecond)
				}
				tt.Frame()
				if !ready() {
					w := s.sessions.Current()
					t.Fatalf("KWDB UI timeout, phase %s, error %s, metadata %v", w.Pending, w.Error, w.Errors)
				}
			}
			click(ct, "搜索连接类型")
			ct.Type("KWDB")
			ct.Frame()
			if err := ct.Click(locales.Text("选择 ") + "KWDB"); err != nil {
				t.Fatal(err)
			}
			capture(ct, "chooser")
			click(ct, "下一步")
			if s.connectionStep != 1 || s.connectionEditor.Draft().Kind != connections.KWDB || s.ConnectionWindowTitle() != locales.Text("新建连接")+" (KWDB)" {
				t.Fatal("chooser lost KWDB product identity")
			}
			uri := url.URL{Scheme: "kwdb", User: url.UserPassword(p.Username, secret), Host: p.Host + ":" + strconv.Itoa(int(port)), Path: "/" + p.Database, RawQuery: "sslmode=disable"}
			if err := s.connectionEditor.ImportURI(uri.String()); err != nil {
				t.Fatal("KWDB URI import failed")
			}
			s.connectionEditor.Draft().Name = "KWDB live grid"
			ct.Frame()
			if secret != "" {
				click(ct, "保存密码")
			}
			click(ct, "高级")
			capture(ct, "advanced")
			click(ct, "SSL")
			capture(ct, "ssl")
			click(ct, "常规")
			click(ct, "测试连接")
			wait(ct, func() bool { return !s.connectionEditor.Testing() })
			if !ct.HasText(fmt.Sprintf(locales.Text("%s 连接测试成功（已关闭测试会话）"), "KWDB")) || s.connectionEditor.Error() != "" {
				t.Fatal("KWDB connection test failed", s.connectionEditor.Error())
			}
			capture(ct, "editor")
			click(ct, "保存连接")
			saved, err := profiles.List(ctx)
			if err != nil || len(saved) != 1 {
				t.Fatal("KWDB profile was not saved", err, s.connectionEditor.Error())
			}
			profile := saved[0]
			if profile.Kind != connections.KWDB || profile.Database != p.Database || profile.Port != p.Port || s.runtime.IsConnected(profile.ID) {
				t.Fatal("KWDB test or save changed connection identity or published a session")
			}
			s.selectProfileByName(profile.Name)
			var services ui.Services
			tt := ui.NewTester(func(c *ui.Context) { services = c.Services(); s.View(c) }, 1400, 900)
			click(tt, "连接所选数据库")
			wait(tt, func() bool { return s.sessions.StatusFor(profile.ID) != "连接中" })
			w := s.sessions.Current()
			if w.Status != "已连接" || w.Kind != connections.KWDB || !s.runtime.IsConnected(profile.ID) {
				t.Fatal("KWDB session not connected", w.Error)
			}
			generation := s.runtime.Generation(profile.ID)
			s.navigation.Filter.Engine = connections.KWDB
			if !s.navigation.ProfileVisible(profile) || s.navigation.ProfileVisible(connections.Profile{Kind: connections.PostgreSQL, Name: profile.Name}) {
				t.Fatal("KWDB navigation filter lost product identity")
			}
			s.submitNavigation(services, navigation.DatabaseNode(profile.ID, schema))
			wait(tt, func() bool { return w.Pending == "" && w.Cache[schema] != nil })
			n := contract.NamespaceRef{ProfileID: profile.ID, Catalog: profile.Database, Schema: schema}
			if len(w.Cache[schema]) != 1 || w.Cache[schema][0].Ref != n.Object("table", "records") {
				t.Fatal("KWDB browser returned an unexpected object")
			}
			s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: profile.ID, Database: schema, Object: "records", Category: "表"})
			data := s.currentTab().data
			if data == nil || data.Object() != n.Object("table", "records") {
				t.Fatal("KWDB shared grid lost the qualified object")
			}
			wait(tt, func() bool { return !data.Busy() })
			if page := data.Page(); page == nil || len(page.Rows) != 2 || len(page.Rows[0]) != 3 || len(page.Rows[1]) != 3 || page.Rows[0][1].Text != "before" || !page.Rows[1][2].Null {
				t.Fatal("KWDB grid read failed", data.Error())
			}
			s.dataWorkspace.EditCell(services, data, 0, "note", contract.Cell{Kind: contract.Text, Text: "saved by KWDB grid"})
			tt.Frame()
			click(tt, "保存数据更改")
			wait(tt, func() bool { return !data.Busy() })
			if data.Error() != "" || data.Page() == nil || len(data.Page().Rows) != 2 || len(data.Page().Rows[0]) != 3 || data.Page().Rows[0][1].Text != "saved by KWDB grid" {
				t.Fatal("KWDB grid save failed", data.Error())
			}
			if rows := run(t, "SELECT note FROM "+table+" WHERE id=1").Rows; len(rows) != 1 || len(rows[0]) != 1 || rows[0][0] != "saved by KWDB grid" {
				t.Fatal("independent KWDB connection did not observe the saved edit")
			}
			capture(tt, "grid")

			s.openQuery()
			query := s.currentTab().query
			if query == nil || query.Database() != schema || s.sqlNamespace(profile.ID, schema) != n {
				t.Fatal("KWDB SQL lost the original schema")
			}
			statement := "SELECT note, amount FROM records WHERE id=1"
			checkSQL := func() {
				t.Helper()
				query.Editor.Buffer.Set(statement)
				query.Editor.Select(0, len(statement))
				tt.Frame()
				click(tt, "运行当前或选中 SQL")
				wait(tt, func() bool { return !query.Loading() })
				result := query.Result()
				if result == nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || len(result.Sets[0].Rows[0]) != 2 {
					t.Fatal("KWDB SELECT failed", query.Error())
				}
				row := result.Sets[0].Rows[0]
				if row[0].Text != "saved by KWDB grid" || row[1].Kind != contract.Decimal || row[1].Text != "9007199254740993.1250" {
					t.Fatal("KWDB SQL changed typed values")
				}
			}
			checkSQL()
			capture(tt, "sql")
			if explain, err := s.sqlBuildExplain(profile.ID, statement); !errors.Is(err, contract.ErrUnsupported) || explain != "" {
				t.Fatal("KWDB unexpectedly generated an execution plan")
			}
			s.sqlWorkspace.Explain(query)
			tt.Frame()
			if query.Loading() || query.Error() != contract.ErrUnsupported.Error() || tt.HasText(locales.Text("执行计划 SQL")) {
				t.Fatal("KWDB offered an unsupported execution plan")
			}

			draft := "INSERT INTO " + table + " (id, note) VALUES (99, 'must not run')"
			query.Editor.Buffer.Set(draft)
			tt.Frame()
			s.disconnectMySQLProfile(profile.ID)
			tt.Frame()
			if s.runtime.IsConnected(profile.ID) || !query.NeedsRecovery() || query.RecoveryProfile() != profile.ID || query.Editor.Buffer.String() != draft || data.Page() != nil {
				t.Fatal("KWDB disconnect lost the draft or kept the old grid")
			}
			capture(tt, "disconnected")
			click(tt, "恢复原连接")
			wait(tt, func() bool { return s.sessions.StatusFor(profile.ID) != "连接中" })
			if !query.NeedsRecovery() || s.runtime.Generation(profile.ID) <= generation {
				t.Fatal("KWDB reconnect failed or reused the old physical session")
			}
			click(tt, "建立新物理会话（不执行现有 SQL）")
			wait(tt, func() bool { return !query.NeedsRecovery() && !query.Loading() })
			if query.Editor.Buffer.String() != draft || query.ProfileID() != profile.ID || query.Database() != schema {
				t.Fatal("KWDB recovery changed draft text or identity")
			}
			if rows := run(t, "SELECT id FROM "+table+" WHERE id=99").Rows; len(rows) != 0 {
				t.Fatal("KWDB recovery replayed the retained SQL")
			}
			capture(tt, "recovered")
			checkSQL()
		})
	}
}
