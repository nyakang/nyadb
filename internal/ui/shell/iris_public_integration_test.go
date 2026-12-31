package shell

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
	"github.com/nyakang/nyadb/internal/services/iris"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/connectioneditor"
	"github.com/nyakang/nyadb/internal/ui/navigation"
)

func TestIRISPublicChooserDriverSchemaQueryRecovery(t *testing.T) {
	if os.Getenv("NYADB_IRIS_IT") != "1" {
		t.Skip("requires disposable loopback USER and an original IRIS package")
	}
	secret, err := os.ReadFile(os.Getenv("NYADB_IRIS_PASSWORD_FILE"))
	if err != nil || len(strings.TrimSpace(string(secret))) == 0 {
		t.Fatal("missing fixture password")
	}
	password := strings.TrimSpace(string(secret))
	ctx := context.Background()
	store, err := driverstore.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	product := driverstore.Product{Key: "iris", Runtime: "java", MainClass: "com.dbx.agent.iris.IrisAgent"}
	s, _, _, path := profileTestState(t)
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	s.SetDriverPackages(connectioneditor.DriverPackages{
		List: func(ctx context.Context, k connections.Kind, dir string) ([]connections.ManagedDriver, error) {
			if k != connections.IRIS {
				return nil, connections.ErrInvalid
			}
			return store.List(ctx, product)
		},
		Import: func(ctx context.Context, k connections.Kind, dir, file string) (connections.ManagedDriver, error) {
			if k != connections.IRIS {
				return connections.ManagedDriver{}, connections.ErrInvalid
			}
			return store.Import(ctx, product, file)
		},
	})
	s.SetEngineFilePicker(func(k EngineFile, row int, v uint64) {
		if k != IRISDriverPackageFile {
			t.Fatal("foreign picker")
		}
		s.SelectEngineFile(k, row, v, os.Getenv("NYADB_IRIS_PACKAGE"))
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
		t.Fatal("IRIS UI did not settle")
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
		if dir := os.Getenv("NYADB_IRIS_EVIDENCE"); dir != "" {
			writeDomainCapture(t, dir, "iris-"+stage, tt)
		}
	}
	click("搜索连接类型")
	tt.Type("IRIS")
	click("选择 InterSystems IRIS")
	capture("chooser")
	click("下一步")
	wait(func() bool { return !s.connectionEditor.DriverBusy() })
	if s.connectionEditor.Draft().Kind != connections.IRIS {
		t.Fatal("wrong product")
	}
	click("导入驱动包")
	wait(func() bool { return !s.connectionEditor.DriverBusy() })
	if pin := s.connectionEditor.Draft().IRISOptions.DriverSHA256; pin == "" || pin != os.Getenv("NYADB_IRIS_SHA256") {
		t.Fatal("pin mismatch")
	}
	input := func(label, value string) {
		t.Helper()
		click(label)
		tt.Command("selectAll")
		tt.Type(value)
		tt.Frame()
	}
	input("连接名称", "IRIS UI")
	input("主机", "127.0.0.1")
	input("端口", os.Getenv("NYADB_IRIS_PORT"))
	input("IRIS 命名空间", "user")
	click("高级")
	input("IRIS 连接超时（秒）", "100")
	input("IRIS 查询超时（秒）", "60")
	capture("advanced")
	click("常规")
	input("连接密码", password)
	click("保存凭据")
	click("测试连接")
	wait(func() bool { return !s.connectionEditor.Testing() })
	if s.connectionEditor.Error() != "" || !tt.HasText("InterSystems IRIS 连接测试成功（已关闭测试会话）") {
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
	s.SetCredentialVault(vault)
	s.selectProfileByName("IRIS UI")
	p, ok := s.currentProfile()
	if !ok || p.Database != "USER" || p.IRISOptions.QueryTimeoutSeconds != 60 || p.IRISOptions.DriverSHA256 != os.Getenv("NYADB_IRIS_SHA256") {
		t.Fatal("lost saved settings")
	}
	// A separate real fixture session owns setup and cleanup, even across UI disconnect.
	fixture, err := (iris.Provider{}).Open(ctx, p, password)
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
		r, e := lease.Execute(ctx, "", source)
		if e != nil {
			t.Fatal("fixture SQL", e)
		}
		return r
	}
	schema := fmt.Sprintf("NYAUI%d", time.Now().UnixNano())
	run("CREATE TABLE " + schema + ".ITEMS(RecordKey INTEGER NOT NULL PRIMARY KEY, LABEL VARCHAR(40))")
	defer run("DROP TABLE " + schema + ".ITEMS")
	run("INSERT INTO " + schema + ".ITEMS (RecordKey,LABEL) VALUES (1,'original')")
	run("CREATE VIEW " + schema + ".SUMMARY AS SELECT * FROM " + schema + ".ITEMS")
	defer run("DROP VIEW " + schema + ".SUMMARY")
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
	if len(items) != 3 {
		t.Fatal("missing IRIS objects", s.sessions.Current().Errors)
	}
	for _, item := range items {
		if item.Ref.Kind == "procedure" {
			continue
		}

		s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: p.ID, Database: schema, Object: item.Name, Category: item.Kind})
		grid := s.currentTab().data
		if grid == nil || grid.Object() != item.Ref {
			t.Fatal("wrong grid", item.Ref)
		}
		wait(func() bool { return !grid.Busy() })
		page := grid.Page()
		if page == nil || page.Editable == nil || *page.Editable != (item.Ref.Kind == "table") || len(page.Rows) != 1 || page.Rows[0][1].Value.Text != "original" {
			t.Fatal("grid", grid.Error())
		}
		capture(item.Ref.Kind + "-grid")
		if item.Ref.Kind == "table" {
			if page.RowSnapshots[0] == nil || contract.DataColumnEditAllowed(page, "RecordKey", "update") {
				t.Fatal("key policy")
			}
			click("批量编辑")
			edit := func(value string) {
				t.Helper()
				s.dataWorkspace.EditCell(services, grid, 0, "LABEL", contract.Cell{Kind: contract.Text, Text: value})
				tt.Frame()
				if !grid.HasDraft() {
					t.Fatal("missing draft")
				}
			}
			save := func() {
				t.Helper()
				click("保存数据更改")
				wait(func() bool { return !grid.Busy() })
			}
			readLabel := func() string {
				return run("SELECT LABEL FROM " + schema + ".ITEMS WHERE RecordKey=1").Sets[0].Rows[0][0].Text
			}
			edit("保存 'IRIS'")
			save()
			if grid.HasDraft() || grid.Page() == nil || grid.Page().Rows[0][1].Value.Text != "保存 'IRIS'" || readLabel() != "保存 'IRIS'" {
				t.Fatal("save and refresh", grid.Error())
			}
			capture("edited")
			edit("stale")
			run("UPDATE " + schema + ".ITEMS SET LABEL='original' WHERE RecordKey=1")
			save()
			if !grid.HasDraft() || readLabel() != "original" || !tt.HasText("记录已被修改或删除，请重新加载后再保存") {
				t.Fatal("stale draft or external change lost")
			}
			capture("conflict")
			click("取消数据更改")
			if grid.HasDraft() {
				t.Fatal("discard after rollback")
			}
		}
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
	q.Editor.Buffer.Set("SELECT RecordKey,LABEL FROM " + schema + ".ITEMS")
	click("运行当前或选中 SQL")
	wait(func() bool { return !q.Loading() })
	if q.Result() == nil || len(q.Result().Sets) != 1 || len(q.Result().Sets[0].Rows) != 1 || q.Result().Sets[0].Rows[0][1].Text != "original" {
		t.Fatal("qualified SQL", q.Error())
	}
	capture("query")
	verifyManagedSQLFile(t, s, tt, wait, "SELECT LABEL FROM "+schema+".ITEMS; SELECT 4273 AS Marker;")
	capture("file")
	receipt := q.Result().NativeJSON
	generation := s.runtime.Generation(p.ID)
	pending := "INSERT INTO " + schema + ".ITEMS (RecordKey,LABEL) VALUES(2,'do not replay')"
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
	if q.NeedsRecovery() || q.Result() == nil || q.Result().NativeJSON != receipt || q.Editor.Buffer.String() != pending || s.runtime.Generation(p.ID) <= generation {
		t.Fatal("failed to recover original document")
	}
	if len(run("SELECT RecordKey FROM " + schema + ".ITEMS").Sets[0].Rows) != 1 {
		t.Fatal("replayed SQL")
	}
	capture("recovered")
	s.disconnectMySQLProfile(p.ID)
}
