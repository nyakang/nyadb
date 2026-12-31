package shell

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/engines"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/navigation"
)

func TestKyuubiPublicChooserSchemaQueryRecovery(t *testing.T) {
	if os.Getenv("NYADB_KYUUBI_IT") != "1" {
		t.Skip("requires a disposable loopback Kyuubi Spark SQL server")
	}
	verifyHiveSourceUI(t, connections.Kyuubi, "USING parquet", os.Getenv("NYADB_KYUUBI_EVIDENCE"))
}

func TestImpalaPublicChooserSchemaQueryRecovery(t *testing.T) {
	if os.Getenv("NYADB_IMPALA_IT") != "1" {
		t.Skip("requires an isolated loopback Impala cluster")
	}
	verifyHiveSourceUI(t, connections.Impala, "STORED AS PARQUET", os.Getenv("NYADB_IMPALA_EVIDENCE"))
}

func verifyHiveSourceUI(t *testing.T, kind connections.Kind, storage, dir string) {
	t.Helper()
	product, _ := connections.Describe(kind)
	profileName := product.Label + " UI"
	ctx := context.Background()
	s, _, _, path := profileTestState(t)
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
		t.Fatal("Thrift UI did not settle")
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
		if dir != "" {
			writeDomainCapture(t, dir, string(kind)+"-"+stage, tt)
		}
	}
	click("搜索连接类型")
	tt.Type(string(kind))
	click("选择 " + product.Label)
	capture("chooser")
	click("下一步")
	if s.connectionEditor.Draft().Kind != kind {
		t.Fatal("wrong product")
	}
	input := func(label, value string) {
		t.Helper()
		click(label)
		tt.Command("selectAll")
		tt.Type(value)
		tt.Frame()
	}
	input("连接名称", profileName)
	input("主机", "127.0.0.1")
	input("用户名", string(kind))
	click("测试连接")
	wait(func() bool { return !s.connectionEditor.Testing() })
	if s.connectionEditor.Error() != "" || !tt.HasText(product.Label+" 连接测试成功（已关闭测试会话）") {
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
	s.selectProfileByName(profileName)
	p, ok := s.currentProfile()
	if !ok || p.Kind != kind || p.Database != "default" || p.Port != product.DefaultPort || p.Username != string(kind) || p.TLSMode != "disable" {
		t.Fatal("lost saved settings")
	}
	// A separate real fixture session owns setup and cleanup, even across UI disconnect.
	fixture, err := engines.OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	defer fixture.Close()
	lease, err := fixture.(contract.QueryProvider).ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	run := func(source string) contract.SQLResult {
		t.Helper()
		r, e := lease.Execute(ctx, "default", source)
		if e != nil {
			t.Fatal("fixture SQL", e)
		}
		return r
	}
	schema := fmt.Sprintf("nyaui%d", time.Now().UnixNano())
	run("CREATE DATABASE " + schema)
	defer run("DROP DATABASE " + schema + " CASCADE")
	run("CREATE TABLE " + schema + ".items(id INT,label STRING) " + storage)
	run("INSERT INTO " + schema + ".items VALUES (1,'original')")
	run("CREATE VIEW " + schema + ".summary AS SELECT * FROM " + schema + ".items")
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
	if len(items) != 2 {
		t.Fatal("missing objects", s.sessions.Current().Errors)
	}
	for _, item := range items {
		s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: p.ID, Database: schema, Object: item.Name, Category: item.Kind})
		grid := s.currentTab().data
		if grid == nil || grid.Object() != item.Ref {
			t.Fatal("wrong grid", item.Ref)
		}
		wait(func() bool { return !grid.Busy() })
		page := grid.Page()
		if page == nil || page.Editable == nil || *page.Editable || !page.LiveRead || len(page.Rows) != 1 || page.Rows[0][1].Value.Text != "original" {
			t.Fatal("grid", grid.Error())
		}
		capture(item.Ref.Kind + "-grid")
		s.openMySQLStructure(services, schema, item.Name)
		d := s.currentTab().object
		if d == nil || d.Object() != item.Ref || item.Ref.Catalog != p.Database || item.Ref.Schema != schema {
			t.Fatal("lost qualified structure", item.Ref)
		}
		wait(func() bool { return !d.Loading() })
		if d.Data() == nil || len(d.Data().Columns) != 2 || d.Data().Definition == "" {
			t.Fatal("structure", d.Error())
		}
		capture(item.Ref.Kind)
	}
	s.openQuery()
	q := s.currentTab().query
	if q == nil || q.Database() != schema {
		t.Fatal("wrong query schema")
	}
	wait(func() bool { return !q.Preparing() })
	q.Editor.Buffer.Set("SELECT id,label FROM items")
	click("运行当前或选中 SQL")
	wait(func() bool { return !q.Loading() })
	if q.Result() == nil || len(q.Result().Sets) != 1 || len(q.Result().Sets[0].Rows) != 1 || q.Result().Sets[0].Rows[0][1].Text != "original" {
		t.Fatal("qualified SQL", q.Error())
	}
	capture("query")
	generation := s.runtime.Generation(p.ID)
	pending := "INSERT INTO " + schema + ".items VALUES(2,'do not replay')"
	q.Editor.Buffer.Set(pending)
	s.disconnectMySQLProfile(p.ID)
	tt.Frame()
	if !q.NeedsRecovery() || q.Editor.Buffer.String() != pending {
		t.Fatal("lost pending editor")
	}
	s.sessions.Connect(p, services.Invalidate)
	wait(func() bool { return s.sessions.StatusFor(p.ID) == "已连接" })
	click("建立新物理会话（不执行现有 SQL）")
	wait(func() bool { return !q.Preparing() && !q.Loading() })
	if q.NeedsRecovery() || q.Error() != "" || q.Database() != schema || q.Result() != nil || q.Editor.Buffer.String() != pending || s.runtime.Generation(p.ID) <= generation {
		t.Fatal("failed to recover original document", q.Error(), q.Database(), q.NeedsRecovery())
	}
	if len(run("SELECT id FROM " + schema + ".items").Sets[0].Rows) != 1 {
		t.Fatal("replayed SQL")
	}
	capture("recovered")
	s.disconnectMySQLProfile(p.ID)
}
