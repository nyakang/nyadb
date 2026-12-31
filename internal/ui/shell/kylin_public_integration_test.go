package shell

import (
	"context"
	"os"
	"path/filepath"
	"strings"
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

func TestKylinPublicChooserDriverSchemaQueryRecovery(t *testing.T) {
	dir := os.Getenv("NYADB_KYLIN_FIXTURE")
	if os.Getenv("NYADB_KYLIN_IT") != "1" {
		t.Skip("requires isolated Kylin with the SSB sample project")
	}
	secret, err := os.ReadFile(filepath.Join(dir, "password"))
	if err != nil || len(strings.TrimSpace(string(secret))) == 0 {
		t.Fatal("missing fixture password")
	}
	password := strings.TrimSpace(string(secret))

	store, err := driverstore.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	product := driverstore.Product{Key: "kylin", Runtime: "java", MainClass: "com.dbx.agent.kylin.KylinAgent"}
	s, _, _, path := profileTestState(t)
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	s.SetDriverPackages(connectioneditor.DriverPackages{
		List: func(ctx context.Context, k connections.Kind, dir string) ([]connections.ManagedDriver, error) {
			if k != connections.Kylin {
				return nil, connections.ErrInvalid
			}
			return store.List(ctx, product)
		},
		Import: func(ctx context.Context, k connections.Kind, dir, file string) (connections.ManagedDriver, error) {
			if k != connections.Kylin {
				return connections.ManagedDriver{}, connections.ErrInvalid
			}
			return store.Import(ctx, product, file)
		},
	})
	s.SetEngineFilePicker(func(k EngineFile, row int, v uint64) {
		if k != KylinDriverPackageFile {
			t.Fatal("foreign picker")
		}
		s.SelectEngineFile(k, row, v, filepath.Join(dir, "kylin.zip"))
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
		t.Fatal("Kylin UI did not settle")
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
		if dir := os.Getenv("NYADB_KYLIN_EVIDENCE"); dir != "" {
			writeDomainCapture(t, dir, "kylin-"+stage, tt)
		}
	}
	click("搜索连接类型")
	tt.Type("Kylin")
	click("选择 Apache Kylin")
	capture("chooser")
	click("下一步")
	wait(func() bool { return !s.connectionEditor.DriverBusy() })
	if s.connectionEditor.Draft().Kind != connections.Kylin {
		t.Fatal("wrong product")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "kylin.digest"))
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.TrimSpace(string(raw))
	click("导入驱动包")
	wait(func() bool { return !s.connectionEditor.DriverBusy() })
	if pin := s.connectionEditor.Draft().KylinOptions.DriverSHA256; pin == "" || pin != digest {
		t.Fatal("pin mismatch")
	}
	input := func(label, value string) {
		t.Helper()
		click(label)
		tt.Command("selectAll")
		tt.Type(value)
		tt.Frame()
	}
	input("连接名称", "Kylin UI")
	input("主机", "127.0.0.1")
	input("Kylin 项目", "learn_kylin")

	click("高级")
	input("Kylin 连接超时（秒）", "100")
	input("Kylin 查询超时（秒）", "60")
	capture("advanced")
	click("常规")
	input("连接密码", password)
	click("保存凭据")
	click("测试连接")
	wait(func() bool { return !s.connectionEditor.Testing() })
	if s.connectionEditor.Error() != "" || !tt.HasText("Apache Kylin 连接测试成功（已关闭测试会话）") {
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
	s.selectProfileByName("Kylin UI")
	p, ok := s.currentProfile()
	if !ok || p.Port != 7070 || p.Username != "ADMIN" || p.Database != "learn_kylin" || p.KylinOptions.QueryTimeoutSeconds != 60 || p.KylinOptions.DriverSHA256 != digest {
		t.Fatal("lost saved settings")
	}
	schema := "SSB"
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
		if x.Name == "CUSTOMER" {
			item = x
		}
	}
	if item.Ref != (contract.NamespaceRef{ProfileID: p.ID, Catalog: "learn_kylin", Schema: "SSB"}).Object("table", "CUSTOMER") {
		t.Fatal("missing customer table", s.sessions.Current().Errors)
	}
	s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: p.ID, Database: schema, Object: item.Name, Category: item.Kind})
	grid := s.currentTab().data
	if grid == nil || grid.Object() != item.Ref {
		t.Fatal("wrong grid")
	}
	wait(func() bool { return !grid.Busy() })
	page := grid.Page()
	if page == nil || page.Editable == nil || *page.Editable || len(page.Rows) == 0 || len(page.Columns) != 8 || page.Columns[0] != "C_CUSTKEY" {
		t.Fatal("read-only grid", grid.Error())
	}
	capture("grid")
	s.openMySQLStructure(services, schema, item.Name)
	d := s.currentTab().object
	if d == nil || d.Object() != item.Ref {
		t.Fatal("wrong structure")
	}
	wait(func() bool { return !d.Loading() })
	if d.Data() == nil || len(d.Data().Columns) != 8 || d.Data().Columns[1].Name != "C_NAME" {
		t.Fatal("structure", d.Error())
	}
	capture("structure")
	s.openQuery()
	q := s.currentTab().query
	if q == nil || q.Database() != schema {
		t.Fatal("wrong query schema")
	}
	wait(func() bool { return !q.Preparing() })
	q.Editor.Buffer.Set(`SELECT C_CUSTKEY, C_NAME FROM SSB.CUSTOMER WHERE C_CUSTKEY = 1`)
	click("运行当前或选中 SQL")
	wait(func() bool { return !q.Loading() })
	if q.Result() == nil || len(q.Result().Sets) != 1 || len(q.Result().Sets[0].Rows) != 1 || q.Result().Sets[0].Rows[0][0].Text != "1" {
		t.Fatal("qualified SQL", q.Error())
	}
	capture("query")
	verifyManagedSQLFile(t, s, tt, wait, "SELECT COUNT(*) FROM SSB.CUSTOMER; SELECT 4273;")
	capture("file")
	receipt := q.Result().NativeJSON
	generation := s.runtime.Generation(p.ID)
	pending := "SELECT 'do not replay'"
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
	capture("recovered")
	s.disconnectMySQLProfile(p.ID)
}
