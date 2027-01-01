package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
	"github.com/nyakang/nyadb/internal/services/schemaagent"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/testsupport/routinefixture"
	"github.com/nyakang/nyadb/internal/ui/connectioneditor"
	"github.com/nyakang/nyadb/internal/ui/navigation"
)

func TestVastbasePublicWorkbench(t *testing.T) { verifySchemaWorkbench(t, connections.Vastbase) }
func TestCachePublicWorkbench(t *testing.T)    { verifySchemaWorkbench(t, connections.Cache) }
func TestUXDBPublicWorkbench(t *testing.T)     { verifySchemaWorkbench(t, connections.UXDB) }
func TestVerticaPublicWorkbench(t *testing.T)  { verifySchemaWorkbench(t, connections.Vertica) }
func TestHighGoPublicWorkbench(t *testing.T)   { verifySchemaWorkbench(t, connections.HighGo) }
func TestGBase8aPublicWorkbench(t *testing.T)  { verifySchemaWorkbench(t, connections.GBase8a) }
func TestGBase8sPublicWorkbench(t *testing.T)  { verifySchemaWorkbench(t, connections.GBase8s) }
func TestGBase8cPublicWorkbench(t *testing.T)  { verifySchemaWorkbench(t, connections.GBase8c) }
func TestOscarPublicWorkbench(t *testing.T)    { verifySchemaWorkbench(t, connections.Oscar) }
func TestXuguPublicWorkbench(t *testing.T)     { verifySchemaWorkbench(t, connections.Xugu) }
func TestYashanDBPublicWorkbench(t *testing.T) { verifySchemaWorkbench(t, connections.YashanDB) }

func verifySchemaWorkbench(t *testing.T, kind connections.Kind) {
	key := string(kind)
	prefix := "NYADB_" + strings.ToUpper(key)
	dir := os.Getenv(prefix + "_FIXTURE")
	if os.Getenv(prefix+"_IT") != "1" {
		t.Skip("requires isolated " + key + " with a private writable login schema")
	}
	var login struct {
		Username, Password, Database string
		Port                         uint16
	}
	catalogTable := kind == connections.UXDB
	loginFile := "uilogin.json"
	if catalogTable {
		loginFile = "readonly.json"
	}
	data, err := os.ReadFile(filepath.Join(dir, loginFile))
	if err != nil || json.Unmarshal(data, &login) != nil || login.Username == "" || login.Password == "" || login.Database == "" {
		t.Fatal("fixture login")
	}
	schema := strings.ToUpper(login.Username)
	name := fmt.Sprintf("NYAUI%d", time.Now().UnixNano())
	idColumn, labelColumn := "ID", "LABEL"
	readOnly := kind == connections.GBase8a || catalogTable
	if readOnly || kind == connections.Vastbase || kind == connections.GBase8c || kind == connections.GBase8s || kind == connections.HighGo || kind == connections.Vertica {
		schema, name = strings.ToLower(schema), strings.ToLower(name)
		idColumn, labelColumn = "id", "label"
	}
	if catalogTable {
		schema, name, idColumn, labelColumn = "ux_catalog", "ux_description", "objoid", "classoid"
	}
	target := schema + "." + name
	if kind == connections.GBase8s {
		target = login.Database + "." + name
	}
	desc, _ := connections.Describe(kind)
	title := key + " UI"
	product, err := schemaagent.Product(kind)
	if err != nil {
		t.Fatal(err)
	}
	store, err := driverstore.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, _, _, path := profileTestState(t)
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	s.SetDriverPackages(connectioneditor.DriverPackages{
		Remove: func(ctx context.Context, k connections.Kind, d connections.ManagedDriver) error {
			if k != kind || d.Key != key {
				return connections.ErrInvalid
			}
			return store.RemovePinned(ctx, d.Key, d.Version, d.SHA256)
		},
		List: func(ctx context.Context, k connections.Kind, dir string) ([]connections.ManagedDriver, error) {
			if k != kind {
				return nil, connections.ErrInvalid
			}
			return store.List(ctx, product)
		},
		Import: func(ctx context.Context, k connections.Kind, dir, file string) (connections.ManagedDriver, error) {
			if k != kind {
				return connections.ManagedDriver{}, connections.ErrInvalid
			}
			return store.Import(ctx, product, file)
		},
	})
	var tlsMode, caFile, certFile, keyFile string
	tlsProduct, caPicker := "Vastbase", VastbaseCAFile
	if kind == connections.HighGo {
		tlsProduct, caPicker = "HighGo", HighGoCAFile
	} else if kind == connections.GBase8c {
		tlsProduct, caPicker = "GBase 8c", GBase8cCAFile
	}
	if kind.SupportsSchemaAgentTLS() {
		tlsMode = os.Getenv(prefix + "_TLS")
		if kind == connections.Vastbase && os.Getenv("NYADB_VASTBASE_MTLS") == "1" {
			certFile, keyFile = filepath.Join(dir, "nyadb.crt"), filepath.Join(dir, "nyadb.key")
		}
		if tlsMode == "" {
			tlsMode = kind.SchemaAgentTLSModes()[0]
		}
		if tlsMode == "verify-full" || tlsMode == "verify-ca" {
			caFile = filepath.Join(dir, "ca.pem")
		}
	}
	selectedKey := keyFile
	s.SetEngineFilePicker(func(k EngineFile, row int, v uint64) {
		if k == VastbaseCertificateFile && certFile != "" {
			s.SelectEngineFile(k, row, v, certFile)
			return
		}
		if k == VastbaseKeyFile && keyFile != "" {
			s.SelectEngineFile(k, row, v, selectedKey)
			return
		}
		if k == caPicker && caFile != "" {
			s.SelectEngineFile(k, row, v, caFile)
			return
		}
		if k != SchemaAgentDriverPackageFile {
			t.Fatal("foreign picker")
		}
		s.SelectEngineFile(k, row, v, filepath.Join(dir, key+".zip"))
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
		t.Fatal(key, "UI did not settle")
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
		if dir := os.Getenv(prefix + "_EVIDENCE"); dir != "" {
			writeDomainCapture(t, dir, key+"-"+stage, tt)
		}
	}
	click("搜索连接类型")
	tt.Type(key)
	click("选择 " + desc.Label)
	capture("chooser")
	click("下一步")
	wait(func() bool { return !s.connectionEditor.DriverBusy() })
	if s.connectionEditor.Draft().Kind != kind {
		t.Fatal("wrong product")
	}
	raw, err := os.ReadFile(filepath.Join(dir, key+".digest"))
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.TrimSpace(string(raw))
	click("导入驱动包")
	wait(func() bool { return !s.connectionEditor.DriverBusy() })
	if pin := s.connectionEditor.Draft().SchemaAgentOptions.DriverSHA256; pin == "" || pin != digest {
		t.Fatal("pin mismatch")
	}
	click("移除驱动包")
	capture("remove")
	click("确认移除驱动包")
	wait(func() bool { return !s.connectionEditor.DriverBusy() })
	if a := s.connectionEditor.Draft().SchemaAgentOptions; a.DriverVersion != "" || a.DriverSHA256 != "" {
		t.Fatal("removed pin remained selected")
	}
	click("导入驱动包")
	wait(func() bool { return !s.connectionEditor.DriverBusy() })
	if s.connectionEditor.Draft().SchemaAgentOptions.DriverSHA256 != digest {
		t.Fatal("reimport pin mismatch")
	}
	input := func(label, value string) {
		t.Helper()
		click(label)
		tt.Command("selectAll")
		tt.Type(value)
		tt.Frame()
	}
	input("连接名称", title)
	input("主机", "127.0.0.1")
	if s.connectionEditor.Draft().Port != desc.DefaultPort {
		t.Fatal("default port")
	}
	if login.Port == 0 {
		login.Port = desc.DefaultPort
	}
	if login.Port != desc.DefaultPort {
		input("端口", fmt.Sprint(login.Port))
	}
	input("目标数据库名", login.Database)
	input("用户名", login.Username)

	click("高级")
	if tlsMode != "" {
		if s.connectionEditor.Draft().TLSMode != tlsMode {
			click(tlsProduct + " TLS 模式")
			click(tlsMode)
		}
		if caFile != "" {
			click("选择 " + tlsProduct + " CA 证书")
		}
		if certFile != "" {
			click("选择 Vastbase 客户端证书")
			click("选择 Vastbase 客户端密钥")
		}
	}
	input("连接超时（秒）", "100")
	input("查询超时（秒）", "60")
	capture("advanced")
	click("常规")
	input("连接密码", login.Password)
	click("保存凭据")
	if certFile != "" && tlsMode == "verify-full" {
		click("高级")
		selectedKey = filepath.Join(dir, "mismatch.key")
		click("选择 Vastbase 客户端密钥")
		click("常规")
		click("测试连接")
		wait(func() bool { return !s.connectionEditor.Testing() })
		msg := s.connectionEditor.Error()
		if !strings.Contains(msg, "Vastbase client certificate") || strings.Contains(msg, login.Password) || strings.Contains(msg, selectedKey) {
			t.Fatal("missing safe TLS pair error")
		}
		capture("mismatch")
		click("高级")
		selectedKey = keyFile
		click("选择 Vastbase 客户端密钥")
		click("常规")
	}
	click("测试连接")
	wait(func() bool { return !s.connectionEditor.Testing() })
	if s.connectionEditor.Error() != "" || !tt.HasText(desc.Label+" 连接测试成功（已关闭测试会话）") {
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
	s.selectProfileByName(title)
	p, ok := s.currentProfile()
	if !ok || p.Port != login.Port || p.Username != login.Username || p.Database != login.Database || p.SchemaAgentOptions.QueryTimeoutSeconds != 60 || p.SchemaAgentOptions.DriverSHA256 != digest {
		t.Fatal("lost saved settings")
	}

	if p.TLSMode != tlsMode || p.SchemaAgentOptions.CAFile != caFile || p.SchemaAgentOptions.ClientCertFile != certFile || p.SchemaAgentOptions.ClientKeyFile != keyFile {
		t.Fatal("lost saved TLS settings")
	}

	var run func(string) contract.SQLResult
	if !catalogTable {
		// Own the disposable table on a separate connection so competing
		// changes and saved values are observed outside the UI transaction.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		fixture, err := (schemaagent.Provider{}).Open(ctx, p, login.Password)
		if err != nil {
			t.Fatal(err)
		}
		defer fixture.Close()
		lease, err := fixture.(contract.QueryProvider).ReserveQuery(1)
		if err != nil {
			t.Fatal(err)
		}
		defer lease.Release()
		run = func(source string) contract.SQLResult {
			t.Helper()
			r, e := lease.Execute(ctx, schema, source)
			if e != nil {
				t.Fatal("fixture SQL", e)
			}
			return r
		}
		flagType, flag := "INTEGER", "1"
		if kind == connections.Xugu {
			flagType, flag = "BOOLEAN", "TRUE"
		}
		primary := "INTEGER PRIMARY KEY"
		if kind == connections.Vertica {
			primary += " ENABLED"
		}
		run("CREATE TABLE " + target + " (" + idColumn + " " + primary + "," + labelColumn + " VARCHAR(120), price DECIMAL(12,2), enabled " + flagType + ")")
		defer run("DROP TABLE " + target)
		run("INSERT INTO " + target + " VALUES (1,'你好',12.34," + flag + ")")
		run("INSERT INTO " + target + " VALUES (2,NULL,NULL,NULL)")
	}
	routines := routinefixture.Programs(kind, os.Getenv(prefix+"_MODE"), schema, name, target)
	for _, r := range routines {
		run(r.Create)
		defer run(r.Drop)
	}
	if len(routines) != 0 {
		run("CREATE SEQUENCE " + target + "seq INCREMENT BY -3 MINVALUE -299 MAXVALUE 87 START WITH 77 CACHE 5 CYCLE")
		defer run("DROP SEQUENCE " + target + "seq")
		if kind != connections.HighGo {
			run("CREATE LARGE SEQUENCE " + target + "wide INCREMENT BY 7 MINVALUE 1 MAXVALUE 10000000000000000000000 START WITH 9223372036854775817 CACHE 3 CYCLE")
			defer run("DROP LARGE SEQUENCE " + target + "wide")
		}
	}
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
	ns := contract.NamespaceRef{ProfileID: p.ID, Catalog: login.Database, Schema: schema}
	if kind == connections.GBase8a {
		ns.Schema = ""
	}
	if item.Ref != ns.Object("table", name) {
		t.Fatal("missing fixture table", s.sessions.Current().Errors)
	}
	if len(routines) != 0 {
		if !s.toolbarActionAvailable("函数") || !s.toolbarActionAvailable("其它") {
			t.Fatal("metadata toolbar unavailable")
		}
		nodes := map[string]navigation.Node{}
		for _, key := range s.navigation.Children(navigation.DatabaseNode(p.ID, schema).Key()) {
			category := navigation.Parse(key).Category
			if category != "函数" && category != "存储过程" && category != "序列" {
				continue
			}
			s.navigation.Tree.Open.Add(key)
			for _, child := range s.navigation.Children(key) {
				node := navigation.Parse(child)
				nodes[node.Object] = node
			}
		}
		for i, entry := range routines {
			title := entry.Name
			node, ok := nodes[title]
			if !ok || node.Category != entry.Label {
				t.Fatal("routine missing from navigation", entry.Name)
			}
			s.submitNavigation(services, node)
			tt.Frame()
			tab := s.currentTab()
			if tab == nil || tab.kind != tabProgram || tab.object == nil || tab.object.Object() != ns.Object(entry.Kind, title) || !strings.Contains(tab.object.ProgramData().Definition, entry.Fragment) {
				t.Fatal("routine document", entry.Name)
			}
			capture(fmt.Sprintf("program-%d-%s", i+1, entry.Kind))
		}
		checkSequence := func(suffix, start, maxValue string) {
			t.Helper()
			node, ok := nodes[name+suffix]
			if !ok || node.Category != "序列" {
				t.Fatal("missing sequence node", suffix)
			}
			s.submitNavigation(services, node)
			tt.Frame()
			tab := s.currentTab()
			if tab == nil || tab.kind != tabProgram || tab.object == nil || tab.object.Object() != ns.Object("sequence", name+suffix) || tab.object.ProgramData().Sequence == nil || !tt.HasText(start) || !tt.HasText(maxValue) {
				t.Fatal("sequence document", suffix)
			}
			capture("sequence-" + suffix)
			current := run("SELECT CASE WHEN is_called THEN 'advanced' ELSE last_value::text END FROM " + target + suffix)
			if current.Sets[0].Rows[0][0].Text != start {
				t.Fatal("sequence advanced", suffix)
			}
		}
		checkSequence("seq", "77", "87")
		if kind != connections.HighGo {
			checkSequence("wide", "9223372036854775817", "10000000000000000000000")
		}
		// Opening the procedure must never execute its DELETE.
		r := run("SELECT COUNT(*) FROM " + target)
		if r.Sets[0].Rows[0][0].Text != "2" {
			t.Fatal("opening procedure mutated data")
		}
	}
	s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: p.ID, Database: schema, Object: item.Name, Category: item.Kind})
	grid := s.currentTab().data
	if grid == nil || grid.Object() != item.Ref {
		t.Fatal("wrong grid")
	}
	wait(func() bool { return !grid.Busy() })
	page := grid.Page()
	if page == nil || page.Editable == nil || *page.Editable == readOnly || len(page.Rows) < 2 || !catalogTable && len(page.Rows) != 2 || len(page.Columns) != 4 || page.Columns[0] != idColumn {
		t.Fatal("table and edit permissions", grid.Error())
	}
	capture("grid")
	if !readOnly {
		if page.RowSnapshots[0] == nil || contract.DataColumnEditAllowed(page, idColumn, "update") {
			t.Fatal("key policy")
		}
		click("批量编辑")
		edit := func(text string) {
			t.Helper()
			s.dataWorkspace.EditCell(services, grid, 0, labelColumn, contract.Cell{Kind: contract.Text, Text: text})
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
		label := func() string {
			return run("SELECT " + labelColumn + " FROM " + target + " WHERE " + idColumn + "=1").Sets[0].Rows[0][0].Text
		}
		edit("保存 'A'")
		save()
		if grid.HasDraft() || grid.Page() == nil || grid.Page().Rows[0][1].Value.Text != "保存 'A'" || label() != "保存 'A'" {
			t.Fatal("save and refresh", grid.Error())
		}
		capture("edited")
		edit("stale")
		run("UPDATE " + target + " SET " + labelColumn + "='外部更新' WHERE " + idColumn + "=1")
		save()
		if !grid.HasDraft() || label() != "外部更新" || !tt.HasText("记录已被修改或删除，请重新加载后再保存") {
			t.Fatal("stale draft or external change lost", grid.Error())
		}
		capture("conflict")
		click("取消数据更改")
		if grid.HasDraft() {
			t.Fatal("discard after conflict")
		}
	}
	pgCatalog := kind == connections.HighGo || kind == connections.GBase8c || kind == connections.Vastbase
	if pgCatalog {
		run("CREATE UNIQUE INDEX " + name + "a ON " + target + " (enabled DESC,id ASC)")
		run("CREATE INDEX " + name + "b ON " + target + " (lower(label))")
		// The constraint adds system triggers. Finish grid edits first.
		run("ALTER TABLE " + target + " ADD CONSTRAINT fk_owner FOREIGN KEY(enabled) REFERENCES " + target + "(id) ON UPDATE CASCADE ON DELETE SET NULL")
	}
	pgTriggers := kind == connections.HighGo || kind == connections.GBase8c
	if pgTriggers {
		fn := target + "fn()"
		run("CREATE FUNCTION " + fn + " RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NEW; END $$")
		defer run("DROP FUNCTION " + fn)
		run("CREATE TRIGGER update_label BEFORE UPDATE ON " + target + " FOR EACH ROW EXECUTE PROCEDURE " + fn)
		defer run("DROP TRIGGER update_label ON " + target)
	}
	s.openMySQLStructure(services, schema, item.Name)
	d := s.currentTab().object
	if d == nil || d.Object() != item.Ref {
		t.Fatal("wrong structure")
	}
	wait(func() bool { return !d.Loading() })
	if d.Data() == nil || len(d.Data().Columns) != 4 || d.Data().Columns[1].Name != labelColumn {
		t.Fatal("structure", d.Error())
	}
	capture("structure")
	if pgCatalog {
		click("索引")
		indexes := d.Data().Indexes
		if len(indexes) != 3 || !tt.HasText("PRIMARY") || !tt.HasText("UNIQUE") || !tt.HasText("NORMAL") || !tt.HasText(`"enabled" DESC, "id" ASC`) || len(indexes[2].Columns) != 1 || !strings.Contains(indexes[2].Columns[0].Expression, "lower(") || !tt.HasText(indexes[2].Columns[0].Expression+" ASC") {
			t.Fatal("indexes", indexes)
		}
		capture("indexes")
		click("外键")
		if len(d.Data().ForeignKeys) != 1 || !tt.HasText("fk_owner") || !tt.HasText("enabled") || !tt.HasText(login.Database+" / "+schema) || !tt.HasText(name) || !tt.HasText("SET NULL") || !tt.HasText("CASCADE") {
			t.Fatal("foreign key structure", d.Data().ForeignKeys)
		}
		capture("foreign-keys")
	}
	if pgTriggers {
		click("定义")
		defs := d.Data().Definitions
		if len(defs) != 1 || defs[0].Name != "update_label" || !strings.Contains(defs[0].SQL, "BEFORE UPDATE") || !tt.HasText("trigger · update_label") || !tt.HasText(defs[0].SQL) {
			t.Fatal("trigger definitions", defs)
		}
		if kind == connections.GBase8c {
			ddl := d.Data().Definition
			if !tt.HasText(ddl) || !strings.Contains(ddl, "lower(") || !strings.Contains(ddl, "enabled DESC") || !strings.Contains(ddl, "ON UPDATE CASCADE ON DELETE SET NULL") || strings.Count(ddl, "PRIMARY KEY") != 1 || strings.Index(ddl, "PRIMARY KEY") > strings.Index(ddl, "FOREIGN KEY") {
				t.Fatal("reconstruction order", ddl)
			}
		}
		capture("trigger")
	}
	s.openQuery()
	q := s.currentTab().query
	if q == nil || q.Database() != schema {
		t.Fatal("wrong query schema")
	}
	wait(func() bool { return !q.Preparing() })
	query := "SELECT " + idColumn + "," + labelColumn + " FROM " + target + " WHERE " + idColumn + "=1"
	fileQuery := "SELECT COUNT(*) FROM " + target + "; SELECT 4273 FROM " + target + " WHERE " + idColumn + "=1;"
	if catalogTable {
		query = "SELECT 1,description FROM ux_catalog.ux_description ORDER BY objoid LIMIT 1"
		fileQuery = "SELECT COUNT(*) FROM ux_catalog.ux_description; SELECT 4273 FROM ux_catalog.ux_description LIMIT 1;"
	}
	if pgCatalog {
		backend := func() string {
			t.Helper()
			q.Editor.Buffer.Set("SELECT CAST(pg_catalog.pg_backend_pid() AS VARCHAR(40))")
			click("运行当前或选中 SQL")
			wait(func() bool { return !q.Loading() })
			if q.Result() == nil || len(q.Result().Sets) != 1 || len(q.Result().Sets[0].Rows) != 1 {
				t.Fatal("session id", q.Error())
			}
			pid := q.Result().Sets[0].Rows[0][0].Text
			if _, e := strconv.ParseUint(pid, 10, 64); e != nil {
				t.Fatal("invalid session id", e)
			}
			return pid
		}
		pid := backend()
		const blocked = "SELECT pg_catalog.pg_sleep(20)"
		q.Editor.Buffer.Set(blocked)
		click("运行当前或选中 SQL")
		watch := "SELECT COUNT(*) FROM pg_catalog.pg_stat_activity WHERE pid=" + pid + " AND state='active' AND query LIKE '%pg_sleep%'"
		wait(func() bool {
			if !q.Loading() {
				t.Fatal("sleep ended before observation", q.Error())
			}
			return run(watch).Sets[0].Rows[0][0].Text != "0"
		})
		click("取消")
		wait(func() bool { return !q.Loading() })
		if q.Editor.Buffer.String() != blocked || !strings.Contains(q.Error(), "停止") || run(watch).Sets[0].Rows[0][0].Text != "0" {
			t.Fatal("canceled query", q.Error())
		}
		capture("cancelled")
		t.Log("cancel needs recovery", q.NeedsRecovery())
		if q.NeedsRecovery() {
			click("建立新物理会话（不执行现有 SQL）")
			wait(func() bool { return !q.Preparing() && !q.Loading() })
			if q.NeedsRecovery() || q.Editor.Buffer.String() != blocked {
				t.Fatal("explicit recovery", q.Error())
			}
		} else if backend() != pid {
			t.Fatal("unexpected session change")
		}
	}
	q.Editor.Buffer.Set(query)
	click("运行当前或选中 SQL")
	wait(func() bool { return !q.Loading() })
	if q.Result() == nil || len(q.Result().Sets) != 1 || len(q.Result().Sets[0].Rows) != 1 || q.Result().Sets[0].Rows[0][0].Text != "1" {
		t.Fatal("qualified SQL", q.Error())
	}
	capture("query")
	verifyManagedSQLFile(t, s, tt, wait, fileQuery)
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
