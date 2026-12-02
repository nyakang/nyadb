package shell

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/services/driverstore"
	"github.com/nyakang/nyadb/internal/testsupport/firebirdfixture"
	"github.com/nyakang/nyadb/internal/ui/navigation"
	"github.com/nyakang/nyadb/internal/ui/sessionbrowser"
	"github.com/nyakang/nyadb/locales"
)

func TestFirebirdNativePublicShellChooserGridAndExplicitRecovery(t *testing.T) {
	f := firebirdfixture.Read(t)
	store, e := driverstore.New(filepath.Join(t.TempDir(), "drivers"))
	if e != nil {
		t.Fatal(e)
	}
	driver, e := store.Import(context.Background(), driverstore.Product{Key: "firebird", Runtime: "java", MainClass: "com.dbx.agent.firebird.FirebirdAgent"}, f.Archive)
	if e != nil {
		t.Fatal(e)
	}
	s, _, profiles, _ := profileTestState(t)
	dbruntime.RegisterBuiltins(s.runtime, nil)
	p, _ := connections.Defaults(connections.Firebird)
	p.Name = "Public Firebird shell122"
	p.Host = f.Host
	p.Port = uint16(f.Port)
	p.Database = f.Database
	p.FirebirdOptions.DriverVersion, p.FirebirdOptions.DriverSHA256, p.FirebirdOptions.DriverDirectory = driver.Version, driver.SHA256, driver.Directory
	if os.Getenv("NYADB_FIREBIRD_RACE") == "1" {
		p.FirebirdOptions.ConnectTimeoutSeconds = 120
	}
	p, e = profiles.Create(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	s.loadProfiles()
	s.selectProfileByName(p.Name)
	s.sessions.SetEngineRuntime(sessionbrowser.EngineRuntime{Open: func(c context.Context, p connections.Profile, secret string) (contract.Session, error) {
		return s.runtime.ConnectSession(driverstore.WithRuntimeObserver(c, f.Started), p, secret)
	}, Connect: s.runtime.Connect, Session: s.runtime.Session, Disconnect: s.runtime.Disconnect, Close: s.runtime.Close, IsConnected: s.runtime.IsConnected})
	locale := "zh-Hans"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	s.SetConnectionWindowHost(func() {}, func() {})
	s.openConnectionDialog()
	chooser := ui.NewTester(s.ConnectionWindowView, 920, 780)
	if e = chooser.Click(locales.Text("搜索连接类型")); e != nil {
		t.Fatal(e)
	}
	chooser.Type("Firebird")
	chooser.Frame()
	if e = chooser.Click(locales.Text("选择 ") + "Firebird"); e != nil {
		t.Fatal(e)
	}
	for _, lang := range []string{"en", "zh-Hans"} {
		locale = lang
		chooser.Frame()
		f.Screenshot(t, chooser, lang+"-firebird-public-chooser122")
	}
	if e = chooser.Click(locales.Text("下一步")); e != nil {
		t.Fatal(e)
	}
	if s.connectionEditor.Draft().Kind != connections.Firebird {
		t.Fatal("chooser selected foreign product")
	}
	if e = chooser.Click(locales.Text("取消连接向导")); e != nil {
		t.Fatal(e)
	}
	var services ui.Services
	tt := ui.NewTester(func(c *ui.Context) { services = c.Services(); s.View(c) }, 1280, 800)
	wait := func(done func() bool) {
		t.Helper()
		until := time.Now().Add(150 * time.Second)
		for !done() && time.Now().Before(until) {
			tt.Frame()
			time.Sleep(2 * time.Millisecond)
		}
		tt.Frame()
		if !done() {
			t.Fatal("public Firebird shell did not settle")
		}
	}
	click := func(label string) {
		t.Helper()
		tt.Frame()
		if e := tt.Click(locales.Text(label)); e != nil {
			t.Fatal(e)
		}
	}
	capture := func(stage string) {
		t.Helper()
		for _, lang := range []string{"en", "zh-Hans"} {
			locale = lang
			tt.Frame()
			f.Screenshot(t, tt, lang+"-firebird-public-"+stage+"122")
		}
	}
	taskPanelField(t, tt, fmt.Sprintf(locales.Text("本次 %s 会话密码"), "Firebird"), os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e = tt.RightClick(p.Name); e != nil {
		t.Fatal(e)
	}
	if e = tt.ChooseMenuItem(locales.Text("打开连接")); e != nil {
		t.Fatal(e)
	}
	wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
	if !s.runtime.IsConnected(p.ID) {
		t.Fatal("public connect failed", s.sessions.Current().Error)
	}
	native, e := s.runtime.Session(p.ID)
	if e != nil {
		t.Fatal(e)
	}
	lease, e := native.(contract.QueryProvider).ReserveQuery(12299)
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Release()
	run := func(source string) contract.SQLResult {
		t.Helper()
		r, e := lease.Execute(context.Background(), p.Database, source)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	run("CREATE TABLE PUB_SHELL122(ID BIGINT PRIMARY KEY,TXT VARCHAR(80) CHARACTER SET UTF8,RAW VARBINARY(8),N INTEGER); INSERT INTO PUB_SHELL122 VALUES(9007199254740993,'original 中文😀',x'00FF80',NULL)")
	s.openMySQLDatabase(services, p.Database, true)
	wait(func() bool {
		return s.sessions.Current().Pending == "" && s.sessions.Current().Cache[p.Database] != nil
	})
	s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: p.ID, Database: p.Database, Object: "PUB_SHELL122", Category: "表"})
	tab := s.currentTab()
	if tab == nil || tab.data == nil {
		t.Fatal("public qualified grid missing")
	}
	d := tab.data
	wait(func() bool { return !d.Busy() })
	if d.Page() == nil || d.Error() != "" || d.Object().Catalog != p.Database || d.Object().Schema != "" || d.Object().ProfileID != p.ID {
		t.Fatal("Firebird namespace became a schema", d.Error())
	}
	row := d.Page().Rows[0]
	if row[0].Value.Text != "9007199254740993" || row[1].Value.Text != "original 中文😀" || string(row[2].Value.Bytes) != string([]byte{0, 255, 128}) || row[3].Value.Kind != contract.Null {
		t.Fatal("public grid changed native types")
	}
	capture("grid")
	s.dataWorkspace.EditCell(services, d, 0, "TXT", contract.Cell{Kind: contract.Text, Text: "public edited 中文😀"})
	click("保存数据更改")
	wait(func() bool { return !d.Busy() })
	if d.HasDraft() || d.Error() != "" {
		t.Fatal("public original grid write did not settle", d.Error())
	}
	if run("SELECT TXT FROM PUB_SHELL122").Sets[0].Rows[0][0].Text != "public edited 中文😀" {
		t.Fatal("public edit missing")
	}
	capture("saved")

	s.openMySQLStructure(services, p.Database, "PUB_SHELL122")
	structure := s.currentTab().object
	if structure == nil {
		t.Fatal("public structure missing")
	}
	wait(func() bool { return !structure.Loading() })
	if structure.Data() == nil || structure.Error() != "" || structure.Object().Catalog != p.Database || structure.Object().Schema != "" || len(structure.Data().Columns) != 4 {
		t.Fatal("public structure lost original namespace", structure.Error())
	}
	ddl := false
	for _, definition := range structure.Data().Definitions {
		if definition.Kind == "TABLE DDL" {
			ddl = true
		}
	}
	if !ddl {
		t.Fatal("public structure lost native declaration")
	}
	capture("structure")
	s.openQuery()
	q := s.currentTab().query
	wait(func() bool { return !q.Preparing() && !q.Loading() })
	// A caret inside a PSQL body must dispatch the complete original block only.
	source := "EXECUTE BLOCK RETURNS(N INTEGER) AS BEGIN N=42; SUSPEND; END; INSERT INTO PUB_SHELL122 VALUES(99,'must not run',NULL,NULL)"
	statement := s.sqlStatementAtCaret(p.ID, source, 40)
	if out := run(statement); len(out.Sets) != 1 || out.Sets[0].Rows[0][0].Text != "42" {
		t.Fatal("public caret split PSQL")
	}
	q.Editor.Buffer.Set("SELECT ID,TXT,RAW,N FROM PUB_SHELL122")
	click("运行当前或选中 SQL")
	wait(func() bool { return !q.Loading() })
	if q.Error() != "" || q.Result() == nil {
		t.Fatal("public SQL failed", q.Error())
	}
	receipt := q.Result().NativeJSON
	const unsaved = "INSERT INTO PUB_SHELL122 VALUES(99,'must not replay',NULL,NULL)"
	q.Editor.Buffer.Set(unsaved)
	generation := s.runtime.Generation(p.ID)
	s.disconnectMySQLProfile(p.ID)
	tt.Frame()
	if !q.NeedsRecovery() || q.Editor.Buffer.String() != unsaved || q.Result() == nil || q.Result().NativeJSON != receipt || d.Page() != nil {
		t.Fatal("disconnect lost SQL receipt or retained scoped data")
	}
	capture("disconnected")
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	if e = vault.Set(p.ID, "", os.Getenv("NYADB_FIREBIRD_PASSWORD")); e != nil {
		t.Fatal(e)
	}
	s.sessions.Connect(p, services.Invalidate)
	wait(func() bool { return s.runtime.IsConnected(p.ID) && s.sessions.StatusFor(p.ID) == "已连接" })
	click("建立新物理会话（不执行现有 SQL）")
	wait(func() bool { return !q.Preparing() && !q.Loading() })
	if q.NeedsRecovery() || q.Editor.Buffer.String() != unsaved || q.Result() == nil || q.Result().NativeJSON != receipt || s.runtime.Generation(p.ID) <= generation {
		t.Fatal("recovery lost original text or receipt")
	}
	fresh, e := s.runtime.Session(p.ID)
	if e != nil {
		t.Fatal(e)
	}
	verify, e := fresh.(contract.QueryProvider).ReserveQuery(12298)
	if e != nil {
		t.Fatal(e)
	}
	final, e := verify.Execute(context.Background(), p.Database, "SELECT ID,TXT FROM PUB_SHELL122 ORDER BY ID")
	verify.Release()
	if e != nil || len(final.Sets[0].Rows) != 1 || final.Sets[0].Rows[0][0].Text != "9007199254740993" {
		t.Fatal("public recovery replayed SQL", e)
	}
	capture("recovered")
	f.Evidence(t, "public-shell122.json", map[string]any{"native_desktop": false, "public_chooser": true, "builtin_runtime": true, "server_path_namespace": true, "public_structure_original_DDL": true, "exact_grid_values": true, "native_grid_write": true, "PSQL_caret_boundaries": true, "original_receipt_retained": true, "explicit_recovery_no_replay": true, "original_generation": generation, "new_generation": s.runtime.Generation(p.ID), "receipt": final})
	s.disconnectMySQLProfile(p.ID)
	if e = store.Remove(context.Background(), "firebird", f.Version); e != nil {
		t.Fatal("public shell close kept original driver lease", e)
	}
}
