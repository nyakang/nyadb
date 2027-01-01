package shell

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/db2"
	"github.com/nyakang/nyadb/internal/services/driverstore"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/connectioneditor"
	"github.com/nyakang/nyadb/internal/ui/navigation"
)

func TestDB2PublicChooserDriverSchemaQueryRecovery(t *testing.T) {
	if os.Getenv("NYADB_DB2_IT") != "1" {
		t.Skip("requires disposable loopback NYADBIT and an original Db2 package")
	}
	secret, err := os.ReadFile(os.Getenv("NYADB_DB2_PASSWORD_FILE"))
	if err != nil || len(strings.TrimSpace(string(secret))) == 0 {
		t.Fatal("missing fixture password")
	}
	password := strings.TrimSpace(string(secret))
	ctx := context.Background()
	store, err := driverstore.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	product := driverstore.Product{Key: "db2", Runtime: "java", MainClass: "com.dbx.agent.db2.Db2Agent"}
	s, _, _, path := profileTestState(t)
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	s.SetDriverPackages(connectioneditor.DriverPackages{
		List: func(ctx context.Context, k connections.Kind, dir string) ([]connections.ManagedDriver, error) {
			if k != connections.DB2 {
				return nil, connections.ErrInvalid
			}
			return store.List(ctx, product)
		},
		Import: func(ctx context.Context, k connections.Kind, dir, file string) (connections.ManagedDriver, error) {
			if k != connections.DB2 {
				return connections.ManagedDriver{}, connections.ErrInvalid
			}
			return store.Import(ctx, product, file)
		},
	})
	mode := os.Getenv("NYADB_DB2_TLS")
	certFile := ""
	port := uint16(50000)
	if mode != "" {
		port = 50001
		certFile = filepath.Join(os.Getenv("NYADB_DB2_TLS_DIR"), "server.pem")
	} else {
		mode = "disable"
	}
	s.SetEngineFilePicker(func(k EngineFile, row int, v uint64) {
		if k == DB2ServerCertificateFile && certFile != "" {
			s.SelectEngineFile(k, row, v, certFile)
			return
		}
		if k != DB2DriverPackageFile {
			t.Fatal("foreign picker")
		}
		s.SelectEngineFile(k, row, v, os.Getenv("NYADB_DB2_PACKAGE"))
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
		t.Fatal("Db2 UI did not settle")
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
		if dir := os.Getenv("NYADB_DB2_EVIDENCE"); dir != "" {
			writeDomainCapture(t, dir, "db2-"+stage, tt)
		}
	}
	click("搜索连接类型")
	tt.Type("Db2")
	click("选择 IBM Db2")
	capture("chooser")
	click("下一步")
	wait(func() bool { return !s.connectionEditor.DriverBusy() })
	if s.connectionEditor.Draft().Kind != connections.DB2 {
		t.Fatal("wrong product")
	}
	click("导入驱动包")
	wait(func() bool { return !s.connectionEditor.DriverBusy() })
	if pin := s.connectionEditor.Draft().DB2Options.DriverSHA256; pin == "" || pin != os.Getenv("NYADB_DB2_SHA256") {
		t.Fatal("pin mismatch")
	}
	input := func(label, value string) {
		t.Helper()
		click(label)
		tt.Command("selectAll")
		tt.Type(value)
		tt.Frame()
	}
	input("连接名称", "Db2 UI")
	input("主机", "127.0.0.1")
	if certFile != "" {
		input("端口", "50001")
	}
	input("Db2 数据库", "nyadbit")
	click("高级")
	if certFile != "" {
		click("Db2 TLS 模式")
		click(mode)
		click("选择 Db2 服务器证书")
	}
	input("Db2 连接超时（秒）", "100")
	input("Db2 查询超时（秒）", "20")
	capture("advanced")
	click("常规")
	input("连接密码", password)
	click("保存凭据")
	click("测试连接")
	wait(func() bool { return !s.connectionEditor.Testing() })
	if s.connectionEditor.Error() != "" || !tt.HasText("IBM Db2 连接测试成功（已关闭测试会话）") {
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
	s.selectProfileByName("Db2 UI")
	p, ok := s.currentProfile()
	if !ok || p.Port != port || p.TLSMode != mode || p.DB2Options.CertificateFile != certFile || p.Database != "NYADBIT" || p.DB2Options.QueryTimeoutSeconds != 20 || p.DB2Options.DriverSHA256 != os.Getenv("NYADB_DB2_SHA256") {
		t.Fatal("lost saved settings")
	}
	// A separate real fixture session owns setup and cleanup, even across UI disconnect.
	fixture, err := (db2.Provider{}).Open(ctx, p, password)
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
	run("CREATE SCHEMA " + schema)
	defer run("DROP SCHEMA " + schema + " RESTRICT")
	run("CREATE TABLE " + schema + ".PARENTS (P_ID INTEGER NOT NULL PRIMARY KEY)")
	defer run("DROP TABLE " + schema + ".PARENTS")
	run("INSERT INTO " + schema + ".PARENTS VALUES(1),(2)")
	run("CREATE TABLE " + schema + ".ITEMS(ID INTEGER NOT NULL PRIMARY KEY, LABEL VARCHAR(40), CONSTRAINT FK_ITEM FOREIGN KEY (ID) REFERENCES " + schema + ".PARENTS(P_ID) ON DELETE RESTRICT ON UPDATE NO ACTION)")
	defer run("DROP TABLE " + schema + ".ITEMS")
	run("CREATE INDEX " + schema + `."Mix+ed" ON ` + schema + ".ITEMS (LABEL DESC, ID ASC)")
	run("CREATE INDEX " + schema + `."PRIMARY" ON ` + schema + ".ITEMS (LABEL RANDOM)")
	run("CREATE INDEX " + schema + ".LABEL_UP ON " + schema + ".ITEMS (UPPER(LABEL) DESC)")
	run("CREATE UNIQUE INDEX " + schema + ".WITH_ID ON " + schema + ".ITEMS (LABEL) INCLUDE (ID)")
	run("INSERT INTO " + schema + ".ITEMS VALUES (1,'original')")
	run("CREATE VIEW " + schema + ".V_ITEMS AS SELECT * FROM " + schema + ".ITEMS")
	defer run("DROP VIEW " + schema + ".V_ITEMS")
	triggerSQL := "CREATE TRIGGER " + schema + ".APPLY_INSERT INSTEAD OF INSERT ON " + schema + ".V_ITEMS REFERENCING NEW AS N FOR EACH ROW INSERT INTO " + schema + ".ITEMS VALUES(N.ID,N.LABEL)"
	run(triggerSQL)
	defer run("DROP TRIGGER " + schema + ".APPLY_INSERT")
	run("CREATE FUNCTION " + schema + ".CALC(A INTEGER) RETURNS INTEGER SPECIFIC " + schema + ".CALCI LANGUAGE SQL RETURN A+11")
	defer run("DROP SPECIFIC FUNCTION " + schema + ".CALCI")
	run("CREATE FUNCTION " + schema + ".CALC(A VARCHAR(40)) RETURNS VARCHAR(41) SPECIFIC " + schema + ".CALCT LANGUAGE SQL RETURN A || '文'")
	defer run("DROP SPECIFIC FUNCTION " + schema + ".CALCT")
	run("CREATE PROCEDURE " + schema + ".PURGE() SPECIFIC " + schema + ".ALLROWS LANGUAGE SQL DELETE FROM " + schema + ".ITEMS")
	defer run("DROP SPECIFIC PROCEDURE " + schema + ".ALLROWS")
	run("CREATE PROCEDURE " + schema + ".PURGE(IN K INTEGER) SPECIFIC " + schema + ".ONEROW LANGUAGE SQL DELETE FROM " + schema + ".ITEMS WHERE ID=K")
	defer run("DROP SPECIFIC PROCEDURE " + schema + ".ONEROW")
	run("CREATE SEQUENCE " + schema + ".DOWN AS SMALLINT START WITH 77 INCREMENT BY -3 MINVALUE -299 MAXVALUE 87 CYCLE CACHE 5 ORDER")
	defer run("DROP SEQUENCE " + schema + ".DOWN")
	run("CREATE SEQUENCE " + schema + ".WIDE AS DECIMAL(31,0) START WITH 9223372036854775817 INCREMENT BY 7 MINVALUE 1 MAXVALUE 10000000000000000000000 NO CYCLE NO CACHE NO ORDER")
	defer run("DROP SEQUENCE " + schema + ".WIDE")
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
	if len(items) != 10 || !s.toolbarActionAvailable("函数") || !s.toolbarActionAvailable("其它") {
		t.Fatal("missing Db2 objects", s.sessions.Current().Errors)
	}
	ns := contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: schema}
	programs := map[contract.ObjectRef]string{
		ns.Object("sequence", "DOWN"):                        "CACHE 5\n ORDER;",
		ns.Object("sequence", "WIDE"):                        "NO CACHE\n NO ORDER;",
		ns.Object("function", `"CALC" SPECIFIC "CALCI"`):     "RETURN A+11",
		ns.Object("function", `"CALC" SPECIFIC "CALCT"`):     "RETURN A || '文'",
		ns.Object("procedure", `"PURGE" SPECIFIC "ALLROWS"`): "ALLROWS LANGUAGE SQL DELETE FROM",
		ns.Object("procedure", `"PURGE" SPECIFIC "ONEROW"`):  "WHERE ID=K",
	}
	for _, key := range s.navigation.Children(navigation.DatabaseNode(p.ID, schema).Key()) {
		category := navigation.Parse(key).Category
		if category != "函数" && category != "存储过程" && category != "序列" {
			continue
		}
		s.navigation.Tree.Open.Add(key)
		for _, child := range s.navigation.Children(key) {
			node := navigation.Parse(child)
			s.submitNavigation(services, node)
			tt.Frame()
			tab := s.currentTab()
			if tab == nil || tab.kind != tabProgram || tab.object == nil {
				t.Fatal("Db2 program not opened")
			}
			ref := tab.object.Object()
			fragment, ok := programs[ref]
			if !ok || ref.Name != node.Object || !strings.Contains(tab.object.ProgramData().Definition, fragment) {
				t.Fatal("wrong Db2 program", node.Object)
			}
			if ref.Kind == "sequence" {
				start, maximum := "77", "87"
				if ref.Name == "WIDE" {
					start, maximum = "9223372036854775817", "10000000000000000000000"
				}
				if !tt.HasText(start) || !tt.HasText(maximum) {
					t.Fatal("sequence bounds", ref)
				}
				state := run("SELECT RTRIM(VARCHAR(NEXTCACHEFIRSTVALUE),'.') FROM SYSCAT.SEQUENCES WHERE SEQSCHEMA='" + schema + "' AND SEQNAME='" + ref.Name + "'")
				if state.Sets[0].Rows[0][0].Text != start {
					t.Fatal("viewing sequence advanced counter")
				}
			}
			delete(programs, ref)
			capture(fmt.Sprintf("program-%s-%d", ref.Kind, len(programs)))
		}
	}
	if len(programs) != 0 || run("SELECT COUNT(*) FROM " + schema + ".ITEMS").Sets[0].Rows[0][0].Text != "1" {
		t.Fatal("missing Db2 overload or procedure executed")
	}
	for _, item := range items {
		if item.Name == "LABEL_UP_V" && item.Ref.Kind == "view" { // Db2 creates a backing view for the expression index.
			continue
		}
		if item.Name == "PARENTS" || item.Ref.Kind == "function" || item.Ref.Kind == "procedure" || item.Ref.Kind == "sequence" {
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
			if s.canImportNewTable(p.ID) || s.runtime.Data(p.ID).StreamImporter == nil || !tt.HasText("导入") {
				t.Fatal("Db2 must offer import only on existing tables")
			}
			if page.RowSnapshots[0] == nil || contract.DataColumnEditAllowed(page, "ID", "update") {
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
				return run("SELECT LABEL FROM " + schema + ".ITEMS WHERE ID=1").Sets[0].Rows[0][0].Text
			}
			edit("保存 'Db2'")
			save()
			if grid.HasDraft() || grid.Page() == nil || grid.Page().Rows[0][1].Value.Text != "保存 'Db2'" || readLabel() != "保存 'Db2'" {
				t.Fatal("save and refresh", grid.Error())
			}
			capture("edited")
			edit("stale")
			run("UPDATE " + schema + ".ITEMS SET LABEL='original' WHERE ID=1")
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
		if item.Ref.Kind == "table" {
			click("索引")
			if len(d.Data().Indexes) != 5 || !tt.HasText(`"LABEL" RANDOM`) || !tt.HasText(`"LABEL" ASC INCLUDE ("ID")`) || !tt.HasText("LABEL_UP") || !tt.HasText("Mix+ed") || !tt.HasText(`"LABEL" DESC, "ID" ASC`) || !tt.HasText("PRIMARY") || !tt.HasText("REG") {
				t.Fatal("index structure", d.Data().Indexes)
			}
			capture("indexes")
			click("外键")
			if len(d.Data().ForeignKeys) != 1 || !tt.HasText("引用模式") || !tt.HasText("FK_ITEM") || !tt.HasText("PARENTS") || !tt.HasText("P_ID") || !tt.HasText("RESTRICT") || !tt.HasText("NO ACTION") {
				t.Fatal("foreign key structure", d.Data().ForeignKeys)
			}
			capture("foreign-keys")
		} else {
			click("定义")
			defs := d.Data().Definitions
			if len(defs) != 1 || defs[0].SQL != triggerSQL || !tt.HasText("trigger · "+defs[0].Name) || !tt.HasText(triggerSQL) {
				t.Fatal("missing view trigger", defs)
			}
			capture("trigger")
		}
	}
	s.openQuery()
	q := s.currentTab().query
	if q == nil || q.Database() != schema {
		t.Fatal("wrong query schema")
	}
	wait(func() bool { return !q.Preparing() })
	// Wait for a real server-side operation before clicking Cancel.
	q.Editor.Buffer.Set("VALUES MON_GET_APPLICATION_HANDLE()")
	click("运行当前或选中 SQL")
	wait(func() bool { return !q.Loading() })
	if q.Result() == nil || len(q.Result().Sets) != 1 || len(q.Result().Sets[0].Rows) != 1 {
		t.Fatal("application handle", q.Error())
	}
	h := strings.TrimSpace(q.Result().Sets[0].Rows[0][0].Text)
	if _, err := strconv.ParseUint(h, 10, 64); err != nil {
		t.Fatal("application handle", err)
	}
	releaseLock := holdDB2Row(t, ctx, store, p, password, schema)
	defer releaseLock()
	const blocked = "DELETE FROM ITEMS WHERE ID=1"
	q.Editor.Buffer.Set(blocked)
	click("运行当前或选中 SQL")
	wait(func() bool {
		if !q.Loading() {
			t.Fatal("Db2 command ended before cancellation", q.Error())
		}
		return run("SELECT COUNT(*) FROM TABLE(MON_GET_APPL_LOCKWAIT(NULL,-2)) W WHERE W.REQ_APPLICATION_HANDLE=" + h).Sets[0].Rows[0][0].Text != "0"
	})
	click("取消")
	wait(func() bool { return !q.Loading() })
	if !q.NeedsRecovery() || q.Editor.Buffer.String() != blocked || !strings.Contains(q.Error(), "停止") {
		t.Fatal("cancellation recovery", q.Error())
	}
	releaseLock()
	capture("cancelled")
	click("建立新物理会话（不执行现有 SQL）")
	wait(func() bool { return !q.Preparing() && !q.Loading() })
	if q.NeedsRecovery() || q.Editor.Buffer.String() != blocked {
		t.Fatal("lost cancelled editor", q.Error())
	}
	capture("cancel-recovery")
	q.Editor.Buffer.Set("SELECT ID,LABEL FROM ITEMS")
	click("运行当前或选中 SQL")
	wait(func() bool { return !q.Loading() })
	if q.Result() == nil || len(q.Result().Sets) != 1 || len(q.Result().Sets[0].Rows) != 1 || q.Result().Sets[0].Rows[0][1].Text != "original" {
		t.Fatal("unqualified SQL", q.Error())
	}
	capture("query")
	switch os.Getenv("NYADB_DB2_EXPLAIN_IT") {
	case "missing":
		click("EXPLAIN")
		click("执行 EXPLAIN")
		wait(func() bool { return !q.Loading() })
		if !strings.Contains(q.Error(), "42704") || !strings.Contains(q.Error(), "EXPLAIN tables") || q.NeedsRecovery() {
			t.Fatal("missing plan tables", q.Error())
		}
		capture("plan-unavailable")
		if q.Result() == nil || q.Result().Sets[0].Rows[0][1].Text != "original" || !tt.HasText("original") || tt.HasText("原始计划") {
			t.Fatal("lost original result after plan failure")
		}
	case "1":
		original := q.Result().NativeJSON
		const planSource = "SELECT ID,LABEL FROM ITEMS WHERE ID=1"
		q.Editor.Buffer.Set(planSource)
		click("EXPLAIN")
		capture("plan-preview")
		if !tt.HasText("执行计划 SQL") || tt.HasText("普通 EXPLAIN") {
			t.Fatal("unexpected Db2 plan controls", q.Error())
		}
		click("执行 EXPLAIN")
		wait(func() bool { return !q.Loading() })
		capture("plan")
		if q.Error() != "" || !tt.HasText("RETURN") || !tt.HasText("结构计划") || q.Editor.Buffer.String() != planSource {
			t.Fatal("estimated plan", q.Error())
		}
		click("原始计划")
		capture("plan-raw")
		r := q.Result()
		if r == nil || !strings.Contains(r.NativeJSON, "requestTag") || !strings.Contains(r.Sets[0].Rows[0][0].Text, "operators") || r.Sets[0].Rows[0][0].Truncated {
			t.Fatal("missing native plan")
		}
		click("查询结果")
		capture("plan-query")
		if q.Result() == nil || q.Result().NativeJSON != original || q.Result().Sets[0].Rows[0][1].Text != "original" {
			t.Fatal("original result changed")
		}
		click("结构计划")
		tt.Frame()
		if !tt.HasText("RETURN") || q.NeedsRecovery() {
			t.Fatal("plan lost after switching views")
		}
	}
	verifyManagedSQLFile(t, s, tt, wait, "SELECT LABEL FROM ITEMS; VALUES 4273;")
	capture("file")
	receipt := q.Result().NativeJSON
	generation := s.runtime.Generation(p.ID)
	const pending = "INSERT INTO ITEMS VALUES(2,'do not replay')"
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
	if len(run("SELECT ID FROM " + schema + ".ITEMS").Sets[0].Rows) != 1 {
		t.Fatal("replayed SQL")
	}
	capture("recovered")
	s.disconnectMySQLProfile(p.ID)
}

// Hold a lock outside the UI session and the connection observing lock waits.
func holdDB2Row(t *testing.T, ctx context.Context, store *driverstore.Store, p connections.Profile, password, schema string) func() {
	t.Helper()
	pin, err := store.Acquire(ctx, "db2", p.DB2Options.DriverVersion, p.DB2Options.DriverSHA256)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pin.Close() })
	driver, err := pin.StartJDBCObserved(ctx, "db2", driverstore.JDBCSettings{Direct: true}, agentbridge.Options{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = driver.Close() })
	params := map[string]any{"host": p.Host, "port": p.Port, "database": p.Database, "username": p.Username, "password": password}
	if p.TLSMode != "disable" {
		params["url_params"] = "sslConnection=true;sslClientHostnameValidation=BASIC;sslCertLocation=" + p.DB2Options.CertificateFile + ";"
	}
	locker, _, err := driver.Client.OpenSession(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = locker.Close() })
	if _, err = locker.Call(ctx, "begin_manual_transaction", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	_, err = locker.Call(ctx, "execute_query", map[string]any{"sql": "UPDATE " + schema + ".ITEMS SET LABEL='locked' WHERE ID=1", "maxRows": 1, "timeoutSecs": 15})
	if err != nil {
		_, _ = locker.Close()
		t.Fatal(err)
	}
	released := false
	return func() {
		if !released {
			released = true
			if _, e := locker.Call(ctx, "rollback_manual_transaction", map[string]any{}); e != nil {
				t.Error("rollback lock owner", e)
			}
		}
	}
}
