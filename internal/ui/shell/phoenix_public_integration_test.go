package shell

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
	"github.com/nyakang/nyadb/internal/services/phoenix"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/connectioneditor"
	"github.com/nyakang/nyadb/internal/ui/navigation"
)

func TestPhoenixPublicChooserDriverSchemaQueryRecovery(t *testing.T) {
	for _, mode := range []string{connections.PhoenixQueryServer, connections.PhoenixDirect} {
		t.Run(mode, func(t *testing.T) { testPhoenixPublic(t, mode) })
	}
}
func testPhoenixPublic(t *testing.T, mode string) {
	dir := os.Getenv("NYADB_PHOENIX_FIXTURE")
	if os.Getenv("NYADB_PHOENIX_IT") != "1" {
		t.Skip("requires isolated Phoenix OSS with both original JDBC packages")
	}
	store, err := driverstore.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	product := driverstore.Product{Key: "phoenix", Runtime: "java", MainClass: "app.dbx.jdbc.DbxJdbcPlugin"}
	s, _, _, path := profileTestState(t)
	s.SetDriverPackages(connectioneditor.DriverPackages{
		List: func(ctx context.Context, k connections.Kind, dir string) ([]connections.ManagedDriver, error) {
			if k != connections.Phoenix {
				return nil, connections.ErrInvalid
			}
			return store.List(ctx, product)
		},
		Import: func(ctx context.Context, k connections.Kind, dir, file string) (connections.ManagedDriver, error) {
			if k != connections.Phoenix {
				return connections.ManagedDriver{}, connections.ErrInvalid
			}
			return store.Import(ctx, product, file)
		},
	})
	s.SetEngineFilePicker(func(k EngineFile, row int, v uint64) {
		if k != PhoenixDriverPackageFile {
			t.Fatal("foreign picker")
		}
		s.SelectEngineFile(k, row, v, filepath.Join(dir, mode+".zip"))
	})
	s.SetConnectionWindowHost(func() {}, func() {})
	s.openConnectionDialog()
	tt := ui.NewTester(s.ConnectionWindowView, 960, 850)
	wait := func(ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(240 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if ready() {
				tt.Frame()
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
		t.Fatal("Phoenix UI did not settle")
	}
	click := func(label string) {
		t.Helper()
		tt.Frame()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	capture := func(stage string) {
		t.Helper()
		tt.Frame()
		if dir := os.Getenv("NYADB_PHOENIX_EVIDENCE"); dir != "" {
			writeDomainCapture(t, dir, "phoenix-"+mode+"-"+stage, tt)
		}
	}
	click("搜索连接类型")
	tt.Type("Phoenix")
	click("选择 Apache Phoenix")
	capture("chooser")
	click("下一步")
	wait(func() bool { return !s.connectionEditor.DriverBusy() })
	if s.connectionEditor.Draft().Kind != connections.Phoenix {
		t.Fatal("wrong product")
	}
	port := uint16(2181)
	if mode == connections.PhoenixQueryServer {
		click("Phoenix 连接模式")
		click("Query Server")
		tt.Frame()
		port = 8765
	}
	if s.connectionEditor.Draft().PhoenixOptions.Mode != mode {
		t.Fatal("wrong mode")
	}
	raw, err := os.ReadFile(filepath.Join(dir, mode+".digest"))
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.TrimSpace(string(raw))
	click("导入驱动包")
	wait(func() bool { return !s.connectionEditor.DriverBusy() })
	if pin := s.connectionEditor.Draft().PhoenixOptions.DriverSHA256; pin == "" || pin != digest {
		t.Fatal("pin mismatch")
	}
	input := func(label, value string) {
		t.Helper()
		click(label)
		tt.Command("selectAll")
		tt.Type(value)
		tt.Frame()
	}
	input("连接名称", "Phoenix UI")
	input("主机", "127.0.0.1")

	click("高级")
	input("Phoenix 连接超时（秒）", "210")
	input("Phoenix 查询超时（秒）", "60")
	capture("advanced")
	click("常规")

	click("测试连接")
	wait(func() bool { return !s.connectionEditor.Testing() })
	if s.connectionEditor.Error() != "" || !tt.HasText("Apache Phoenix 连接测试成功（已关闭测试会话）") {
		t.Fatal("connection check", s.connectionEditor.Error())
	}
	capture("tested")
	click("保存连接")
	if s.connectionDialog {
		t.Fatal("profile save", s.connectionEditor.Error())
	}
	db, err := localdb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s = NewWithProfiles(connections.NewService(localdb.NewProfileStore(db)))
	defer s.CloseMySQLSessions()

	s.selectProfileByName("Phoenix UI")
	p, ok := s.currentProfile()
	if !ok || p.Port != port || p.PhoenixOptions.Mode != mode || p.Database != "" || p.PhoenixOptions.QueryTimeoutSeconds != 60 || p.PhoenixOptions.DriverSHA256 != digest {
		t.Fatal("lost saved settings")
	}
	schema := "NYADB"
	name := fmt.Sprintf("NYAUI%d", time.Now().UnixNano())
	target := schema + "." + name
	ctx := context.Background()
	fixture, err := (phoenix.Provider{}).Open(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	defer fixture.Close()
	lease, err := fixture.(contract.QueryProvider).ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	run := func(sql string) contract.SQLResult {
		t.Helper()
		r, e := lease.Execute(ctx, "", sql)
		if e != nil {
			t.Fatal("fixture SQL", sql, e)
		}
		return r
	}
	run("CREATE TABLE " + target + " (ID INTEGER NOT NULL PRIMARY KEY,LABEL VARCHAR)")
	defer run("DROP TABLE " + target)
	run("UPSERT INTO " + target + " VALUES (1,'Phoenix 测试')")
	var services ui.Services
	tt = ui.NewTester(func(c *ui.Context) { services = c.Services(); s.View(c) }, 1400, 950)
	click("连接所选数据库")
	wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
	if !s.runtime.IsConnected(p.ID) {
		t.Fatal("saved connection", s.sessions.Current().Error)
	}
	s.openMySQLDatabase(services, schema, true)
	wait(func() bool { return s.sessions.Current().Pending == "" })
	items := s.sessions.Current().Cache[schema]

	var item contract.DBObject
	for _, x := range items {
		if x.Name == name {
			item = x
		}
	}
	if item.Ref != (contract.NamespaceRef{ProfileID: p.ID, Schema: schema}).Object("table", name) {
		t.Fatal("missing user table", s.sessions.Current().Errors)
	}
	s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: p.ID, Database: schema, Object: item.Name, Category: item.Kind})
	grid := s.currentTab().data
	if grid == nil || grid.Object() != item.Ref {
		t.Fatal("wrong grid")
	}
	wait(func() bool { return !grid.Busy() })
	page := grid.Page()
	if page == nil || page.Editable == nil || *page.Editable || len(page.Rows) != 1 || page.Rows[0][1].Text != "Phoenix 测试" {
		t.Fatal("read-only grid", grid.Error())
	}
	capture("grid")
	s.openMySQLStructure(services, schema, item.Name)
	d := s.currentTab().object
	if d == nil || d.Object() != item.Ref {
		t.Fatal("wrong structure")
	}
	wait(func() bool { return !d.Loading() })
	if d.Data() == nil || len(d.Data().Columns) != 2 || d.Data().Columns[0].Key != "PRI" {
		t.Fatal("structure", d.Error())
	}
	capture("structure")
	s.openQuery()
	q := s.currentTab().query
	if q == nil || q.Database() != schema {
		t.Fatal("wrong query schema")
	}
	wait(func() bool { return !q.Preparing() })
	q.Editor.Buffer.Set("SELECT ID,LABEL FROM " + name)
	click("运行当前或选中 SQL")
	wait(func() bool { return !q.Loading() })
	if q.Result() == nil || len(q.Result().Sets) != 1 || len(q.Result().Sets[0].Rows) != 1 || q.Result().Sets[0].Rows[0][1].Text != "Phoenix 测试" {
		t.Fatal("qualified SQL", q.Error())
	}
	capture("query")
	receipt := q.Result().NativeJSON
	generation := s.runtime.Generation(p.ID)
	pending := "DELETE FROM " + target
	q.Editor.Buffer.Set(pending)
	s.disconnectMySQLProfile(p.ID)
	tt.Frame()
	if receipt == "" || !q.NeedsRecovery() || q.Editor.Buffer.String() != pending {
		t.Fatal("lost pending editor")
	}
	s.sessions.Connect(p, services.Invalidate)
	wait(func() bool { return s.sessions.StatusFor(p.ID) == "已连接" })
	click("建立新物理会话（不执行现有 SQL）")
	wait(func() bool { return !q.Preparing() && !q.Loading() })
	if q.NeedsRecovery() || q.Result() == nil || q.Result().NativeJSON != receipt || q.Editor.Buffer.String() != pending || s.runtime.Generation(p.ID) <= generation {
		t.Fatal("failed to recover original document")
	}
	if got := run("SELECT COUNT(*) FROM " + target); got.Rows[0][0] != "1" {
		t.Fatal("pending delete was replayed")
	}
	capture("recovered")
	s.disconnectMySQLProfile(p.ID)
}
