package shell

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"

	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"

	"github.com/nyakang/nyadb/internal/services/driverstore"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/connectioneditor"
	"github.com/nyakang/nyadb/internal/ui/navigation"
)

func TestAccessPublicFileQueryRecovery(t *testing.T) {
	if os.Getenv("NYADB_ACCESS_IT") != "1" {
		t.Skip("requires verified Access package and Jackcess jars")
	}
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "客户记录.accdb")
	fixture := func(args ...string) {
		t.Helper()
		cmd := []string{"-cp", filepath.Join(os.Getenv("NYADB_ACCESS_JARS"), "*"), "../../services/access/testdata/AccessFixture.java", "V2010", file}
		if out, err := exec.CommandContext(ctx, "java", append(cmd, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("fixture: %v %s", err, out)
		}
	}
	fixture()
	store, err := driverstore.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	product := driverstore.Product{Key: "access", Runtime: "java", MainClass: "com.dbx.agent.access.AccessAgent"}
	s, _, _, path := profileTestState(t)
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	s.SetDriverPackages(connectioneditor.DriverPackages{
		List: func(ctx context.Context, k connections.Kind, dir string) ([]connections.ManagedDriver, error) {
			if k != connections.Access {
				return nil, connections.ErrInvalid
			}
			return store.List(ctx, product)
		},
		Import: func(ctx context.Context, k connections.Kind, dir, file string) (connections.ManagedDriver, error) {
			if k != connections.Access {
				return connections.ManagedDriver{}, connections.ErrInvalid
			}
			return store.Import(ctx, product, file)
		},
	})
	s.SetEngineFilePicker(func(k EngineFile, row int, v uint64) {
		if k == AccessMainFile {
			s.SelectEngineFile(k, row, v, file)
			return
		}
		if k != AccessDriverPackageFile {
			t.Fatal("foreign picker")
		}
		s.SelectEngineFile(k, row, v, os.Getenv("NYADB_ACCESS_PACKAGE"))
	})
	s.SetConnectionWindowHost(func() {}, func() {})
	s.openConnectionDialog()
	tt := ui.NewTester(s.ConnectionWindowView, 960, 850)
	wait := func(ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(120 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if ready() {
				tt.Frame()
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
		t.Fatal("Access UI did not settle")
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
		if dir := os.Getenv("NYADB_ACCESS_EVIDENCE"); dir != "" {
			writeDomainCapture(t, dir, "access-"+stage, tt)
		}
	}
	click("搜索连接类型")
	tt.Type("Access")
	click("选择 Microsoft Access")
	capture("chooser")
	click("下一步")
	wait(func() bool { return !s.connectionEditor.DriverBusy() })
	if s.connectionEditor.Draft().Kind != connections.Access {
		t.Fatal("wrong product")
	}
	click("导入驱动包")
	wait(func() bool { return !s.connectionEditor.DriverBusy() })
	if pin := s.connectionEditor.Draft().AccessOptions.DriverSHA256; pin == "" || pin != os.Getenv("NYADB_ACCESS_SHA256") {
		t.Fatal("pin mismatch")
	}
	input := func(label, value string) {
		t.Helper()
		click(label)
		tt.Command("selectAll")
		tt.Type(value)
		tt.Frame()
	}
	input("连接名称", "Access UI")
	click("浏览文件")
	tt.Frame()
	if s.connectionEditor.Draft().Database != file {
		t.Fatal("file picker")
	}
	click("高级")
	input("Access 连接超时（秒）", "100")
	input("Access 查询超时（秒）", "20")
	capture("advanced")
	click("常规")

	click("测试连接")
	wait(func() bool { return !s.connectionEditor.Testing() })
	if s.connectionEditor.Error() != "" || !tt.HasText("Microsoft Access 连接测试成功（已关闭测试会话）") {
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
	s.selectProfileByName("Access UI")
	p, ok := s.currentProfile()
	if !ok || p.Database != file || p.AccessOptions.QueryTimeoutSeconds != 20 || p.AccessOptions.DriverSHA256 != os.Getenv("NYADB_ACCESS_SHA256") {
		t.Fatal("lost saved settings")
	}
	catalog := filepath.Base(file)
	var services ui.Services
	tt = ui.NewTester(func(c *ui.Context) { services = c.Services(); s.View(c) }, 1400, 950)
	click("连接所选数据库")
	wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
	if !s.runtime.IsConnected(p.ID) {
		t.Fatal("saved connection", s.sessions.Current().Error)
	}
	s.openMySQLDatabase(services, catalog, true)
	wait(func() bool { return s.sessions.Current().Pending == "" })
	items := s.sessions.Current().Cache[catalog]
	if len(items) != 1 || items[0].Name != "Records" || items[0].Ref.Catalog != catalog || items[0].Ref.ProfileID != p.ID {
		t.Fatal("missing file tables", items, s.sessions.Current().Errors)
	}
	s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: p.ID, Database: catalog, Object: items[0].Name, Category: items[0].Kind})
	grid := s.currentTab().data
	if grid == nil || grid.Object() != items[0].Ref {
		t.Fatal("missing file grid")
	}
	wait(func() bool { return !grid.Busy() })
	page := grid.Page()
	if page == nil || page.Editable == nil || !*page.Editable || !page.StableOrder || len(page.Rows) != 1 || page.Rows[0][1].Value.Text != "原始值" {
		t.Fatal("grid", grid.Error())
	}
	capture("grid")
	click("批量编辑")
	s.dataWorkspace.EditCell(services, grid, 0, "Label", contract.Cell{Kind: contract.Text, Text: "网格已保存"})
	tt.Frame()
	if !grid.HasDraft() {
		t.Fatal("missing draft")
	}
	click("保存数据更改")
	wait(func() bool { return !grid.Busy() })
	if grid.HasDraft() || grid.Page() == nil || grid.Page().Rows[0][1].Value.Text != "网格已保存" {
		t.Fatal("grid save", grid.Error())
	}
	capture("edited")
	s.openMySQLStructure(services, catalog, items[0].Name)
	d := s.currentTab().object
	if d == nil || d.Object() != items[0].Ref {
		t.Fatal("structure missing")
	}
	wait(func() bool { return !d.Loading() })
	if d.Data() == nil || len(d.Data().Columns) != 2 || d.Data().Columns[0].Key != "PRI" {
		t.Fatal("structure", d.Error())
	}
	capture("table")
	s.openQuery()
	q := s.currentTab().query
	if q == nil || q.Database() != catalog {
		t.Fatal("wrong query schema")
	}
	wait(func() bool { return !q.Preparing() })
	q.Editor.Buffer.Set("UPDATE [Records] SET [Label]='已保存' WHERE [ID]=1 AND [Label]='网格已保存'")
	click("运行当前或选中 SQL")
	wait(func() bool { return !q.Loading() })
	if q.Result() == nil || q.Result().AffectedRows != 1 {
		t.Fatal("update", q.Error())
	}
	q.Editor.Buffer.Set("SELECT [ID],[Label] FROM [Records]")
	click("运行当前或选中 SQL")
	wait(func() bool { return !q.Loading() })
	if q.Result() == nil || len(q.Result().Sets) != 1 || len(q.Result().Sets[0].Rows) != 1 || q.Result().Sets[0].Rows[0][1].Text != "已保存" {
		t.Fatal("unqualified SQL", q.Error())
	}
	capture("query")
	verifyManagedSQLFile(t, s, tt, wait, "SELECT [ID] FROM [Records]; SELECT 4273 AS [Marker] FROM [Records];")
	capture("file")
	receipt := q.Result().NativeJSON
	generation := s.runtime.Generation(p.ID)
	const pending = "DELETE FROM [Records]"
	q.Editor.Buffer.Set(pending)
	s.disconnectMySQLProfile(p.ID)
	tt.Frame()
	if grid.Page() != nil || !q.NeedsRecovery() || q.Editor.Buffer.String() != pending {
		t.Fatal("lost pending editor")
	}
	s.sessions.Connect(p, services.Invalidate)
	wait(func() bool { return s.sessions.StatusFor(p.ID) == "已连接" })
	click("建立新物理会话（不执行现有 SQL）")
	wait(func() bool { return !q.Preparing() && !q.Loading() })
	if q.NeedsRecovery() || q.Result() == nil || q.Result().NativeJSON != receipt || q.Editor.Buffer.String() != pending || s.runtime.Generation(p.ID) <= generation {
		t.Fatal("failed to recover original document")
	}
	capture("recovered")
	s.disconnectMySQLProfile(p.ID)
	fixture("已保存")
}
