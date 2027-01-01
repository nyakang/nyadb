package dataworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/access"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/db2"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/services/driverstore"
	"github.com/nyakang/nyadb/internal/services/schemaagent"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

func TestDB2NativeImportWizard(t *testing.T) {
	if os.Getenv("NYADB_DB2_IT") != "1" {
		t.Skip("requires disposable loopback NYADBIT and pinned JCC")
	}
	secret, err := os.ReadFile(os.Getenv("NYADB_DB2_PASSWORD_FILE"))
	if err != nil || strings.TrimSpace(string(secret)) == "" {
		t.Fatal("missing fixture password")
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Minute)
	defer stop()
	store, err := driverstore.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	archive, err := os.Open(os.Getenv("NYADB_DB2_PACKAGE"))
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	digest := os.Getenv("NYADB_DB2_SHA256")
	manifest, err := store.Install(ctx, archive, digest)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := connections.Defaults(connections.DB2)
	p.ID, p.Name, p.Host, p.Username, p.Database = 1212, "Db2 import", "127.0.0.1", "db2inst1", "NYADBIT"
	p.DB2Options.DriverVersion, p.DB2Options.DriverSHA256 = manifest.Version, digest
	p.DB2Options.ConnectTimeoutSeconds, p.DB2Options.QueryTimeoutSeconds = 100, 60
	m := dbruntime.New()
	defer m.Close()
	m.Register(connections.DB2, db2.Provider{Store: store})
	if err = m.Connect(ctx, p, strings.TrimSpace(string(secret))); err != nil {
		t.Fatal(err)
	}
	session, err := m.Session(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	provider, err := contract.Require[contract.QueryProvider](session)
	if err != nil {
		t.Fatal(err)
	}
	l, err := provider.ReserveQuery(99)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	name := fmt.Sprintf("NYAIMPORT%d", time.Now().UnixNano())
	if _, err = l.Execute(ctx, "DB2INST1", "CREATE TABLE "+name+"(ID BIGINT NOT NULL PRIMARY KEY,N DECIMAL(28,20),T VARCHAR(128))"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 90*time.Second)
		defer stop()
		if _, err := l.Execute(cleanup, "DB2INST1", "DROP TABLE "+name); err != nil {
			t.Error(err)
		}
	}()
	if _, err = l.Execute(ctx, "DB2INST1", "INSERT INTO "+name+" VALUES(1,1.25,'original')"); err != nil {
		t.Fatal(err)
	}
	runGridImportWizard(t, ctx, m, p, l, "DB2INST1", name, "ID,N,T", "23505")
}

func TestHighGoNativeImportWizard(t *testing.T) {
	testSchemaImportWizard(t, connections.HighGo)
}

func TestYashanDBNativeImportWizard(t *testing.T) {
	testSchemaImportWizard(t, connections.YashanDB)
}

func testSchemaImportWizard(t *testing.T, kind connections.Kind) {
	t.Helper()
	prefix := "NYADB_" + strings.ToUpper(string(kind))
	if os.Getenv(prefix+"_IT") != "1" {
		t.Skip("requires isolated " + string(kind) + " fixture")
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Minute)
	defer stop()
	dir := os.Getenv(prefix + "_FIXTURE")
	var login struct {
		Username, Password, Database string
		Port                         uint16
	}
	raw, err := os.ReadFile(filepath.Join(dir, "login.json"))
	if err != nil || json.Unmarshal(raw, &login) != nil || login.Password == "" {
		t.Fatal("fixture login")
	}
	store, err := driverstore.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	product, err := schemaagent.Product(kind)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := store.Import(ctx, product, filepath.Join(dir, string(kind)+".zip"))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := connections.Defaults(kind)
	p.ID, p.Name, p.Host, p.Username, p.Database = 1213, string(kind)+" import", "127.0.0.1", login.Username, login.Database
	if login.Port != 0 {
		p.Port = login.Port
	}
	a := &p.SchemaAgentOptions
	a.DriverVersion, a.DriverSHA256 = pin.Version, pin.SHA256
	a.ConnectTimeoutSeconds, a.QueryTimeoutSeconds = 120, 60
	if mode := os.Getenv(prefix + "_TLS"); mode != "" {
		p.TLSMode = mode
	}
	if p.TLSMode == "verify-full" || p.TLSMode == "verify-ca" {
		a.CAFile = filepath.Join(dir, "ca.pem")
	}
	m := dbruntime.New()
	defer m.Close()
	m.Register(kind, schemaagent.Provider{Store: store})
	if err = m.Connect(ctx, p, login.Password); err != nil {
		t.Fatal(err)
	}
	l := gridImportLease(t, m, p.ID)
	defer l.Release()
	if kind == connections.YashanDB {
		name := fmt.Sprintf("NYAIMPORT%d", time.Now().UnixNano())
		if _, err = l.Execute(ctx, "NYADB", "CREATE TABLE NYADB."+name+"(ID INTEGER PRIMARY KEY,N DECIMAL(18,14),T VARCHAR(120))"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			if _, e := l.Execute(cleanup, "NYADB", "DROP TABLE NYADB."+name); e != nil {
				t.Error(e)
			}
		}()
		if _, err = l.Execute(ctx, "NYADB", "INSERT INTO NYADB."+name+" VALUES(1,1.25,'original')"); err != nil {
			t.Fatal(err)
		}
		runGridImportWizard(t, ctx, m, p, l, "NYADB", name, "ID,N,T", "SQLSTATE 23000 vendor 2030")
		return
	}
	name := fmt.Sprintf("nyaimport%d", time.Now().UnixNano())
	if _, err = l.Execute(ctx, "nyadb", "CREATE TABLE nyadb."+name+"(id BIGINT PRIMARY KEY,n DECIMAL(28,20),t VARCHAR(128))"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		if _, e := l.Execute(cleanup, "nyadb", "DROP TABLE nyadb."+name); e != nil {
			t.Error(e)
		}
	}()
	data := m.Data(p.ID)
	if !data.Capabilities.Import || data.Importer == nil || data.StreamImporter == nil {
		t.Fatal("missing HighGo imports")
	}
	if _, e := data.Importer(ctx, p.ID, "nyadb", name, contract.DataImportRequest{Edits: []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"id": {Text: "1"}}}}}); !errors.Is(e, contract.ErrDataReadOnly) {
		t.Fatal("unsupported precision accepted", e)
	}
	if _, err = l.Execute(ctx, "nyadb", "ALTER TABLE nyadb."+name+" ALTER COLUMN n TYPE DECIMAL(18,14)"); err != nil {
		t.Fatal(err)
	}
	if _, err = l.Execute(ctx, "nyadb", "INSERT INTO nyadb."+name+" VALUES(1,1.25,'original')"); err != nil {
		t.Fatal(err)
	}
	runGridImportWizard(t, ctx, m, p, l, "nyadb", name, "id,n,t", "23505")
}

func TestAccessNativeImportWizard(t *testing.T) {
	if os.Getenv("NYADB_ACCESS_IT") != "1" {
		t.Skip("requires verified UCanAccess package and Jackcess jars")
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Minute)
	defer stop()
	path := filepath.Join(t.TempDir(), "数据.accdb")
	fixture := func(args ...string) {
		t.Helper()
		cmd := []string{"-cp", filepath.Join(os.Getenv("NYADB_ACCESS_JARS"), "*"), "../../services/access/testdata/AccessFixture.java", "V2010", path}
		if out, e := exec.CommandContext(ctx, "java", append(cmd, args...)...).CombinedOutput(); e != nil {
			t.Fatalf("fixture %v %s", e, out)
		}
	}
	fixture()
	store, err := driverstore.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	archive, err := os.Open(os.Getenv("NYADB_ACCESS_PACKAGE"))
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	digest := os.Getenv("NYADB_ACCESS_SHA256")
	manifest, err := store.Install(ctx, archive, digest)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := connections.Defaults(connections.Access)
	p.ID, p.Name, p.Database = 1214, "Access import", path
	p.AccessOptions.DriverVersion, p.AccessOptions.DriverSHA256 = manifest.Version, digest
	p.AccessOptions.ConnectTimeoutSeconds, p.AccessOptions.QueryTimeoutSeconds = 120, 60
	m := dbruntime.New()
	defer m.Close()
	m.Register(connections.Access, access.Provider{Store: store})
	if err = m.Connect(ctx, p, ""); err != nil {
		t.Fatal(err)
	}
	l := gridImportLease(t, m, p.ID)
	runGridImportWizard(t, ctx, m, p, l, filepath.Base(path), "Records", "ID,Label", "23505")
	l.Release()
	m.Close()
	fixture("原始值", "imported 中文")
}

func gridImportLease(t *testing.T, m *dbruntime.Manager, id int64) contract.QueryLease {
	t.Helper()
	session, err := m.Session(id)
	if err != nil {
		t.Fatal(err)
	}
	provider, err := contract.Require[contract.QueryProvider](session)
	if err != nil {
		t.Fatal(err)
	}
	l, err := provider.ReserveQuery(99)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func runGridImportWizard(t *testing.T, ctx context.Context, m *dbruntime.Manager, p connections.Profile, l contract.QueryLease, database, name, header, code string) {
	t.Helper()
	session, err := m.Session(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	state := Session{ProfileID: p.ID, Generation: session.Generation(), Connected: true}
	s := New(Dependencies{Session: func() Session { return state }, Runtime: func() Runtime { return m.Data(p.ID) }})
	d := s.OpenObject(1, m.Namespace(p.ID, database).Object("table", name), session.Capabilities())
	defer s.Close(d)
	var services ui.Services
	tt := ui.NewTester(func(c *ui.Context) {
		services = c.Services()
		s.Consume(services)
		theme.Apply(c)
		s.View(c, d)
		s.Modals(c)
	}, 1280, 850)
	wait := func(done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(90 * time.Second); !done() && time.Now().Before(deadline); {
			tt.Frame()
			time.Sleep(40 * time.Millisecond)
		}
		if !done() {
			t.Fatal("native wizard did not settle", d.err, d.transfer.Err)
		}
		tt.Frame()
	}
	capture := func(stage string) {
		t.Helper()
		tt.Frame()
		if dir := os.Getenv("NYADB_" + strings.ToUpper(string(p.Kind)) + "_EVIDENCE"); dir != "" {
			f, e := os.Create(filepath.Join(dir, stage+".png"))
			if e != nil {
				t.Fatal(e)
			}
			err := png.Encode(f, tt.Image())
			if e = f.Close(); e != nil || err != nil {
				t.Fatal(err, e)
			}
		}
	}
	s.Load(services, d, false)
	wait(func() bool { return !d.loading })
	if d.page == nil || d.err != "" || !d.editable() {
		t.Fatal("native wizard grid", d.err)
	}
	path := filepath.Join(t.TempDir(), "source.csv")
	importCSV := func(stage, rows string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(header+"\n"+rows), 0600); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click("导入"); err != nil {
			t.Fatal(err)
		}
		d.transfer.OpenDialog = func(mygo.OpenDialogOptions) ([]string, error) { return []string{path}, nil }
		tt.Frame()
		if err := tt.Click("选择文件"); err != nil {
			t.Fatal(err)
		}
		wait(func() bool { return !d.transfer.Busy && d.transfer.Input != nil })
		for i := 0; i < 4; i++ {
			if err := tt.Click("下一步"); err != nil {
				t.Fatal("native import step", i, err)
			}
			if i == 2 {
				capture(stage + "-options")
				if !tt.HasText("每个来源最多追加 500 行到已有的可编辑表。每个来源单独提交。") {
					t.Fatal("missing append limits")
				}
			}
		}
		capture(stage + "-review")
		if d.transfer.ContinueOnError || d.transfer.ExtendedInsert || d.transfer.Target != "existing" || d.importDialect != string(p.Kind) {
			t.Fatal("unsafe defaults")
		}
		if err := tt.Click("完整校验全部源记录"); err != nil {
			t.Fatal(err)
		}
		wait(func() bool { return !d.transfer.Busy && d.transfer.MappedSpool != nil })
		if err := tt.Click("输入表名称以确认导入"); err != nil {
			t.Fatal(err)
		}
		tt.Type(name)
		if err := tt.Click("确认导入"); err != nil {
			t.Fatal(err)
		}
		wait(func() bool { return !d.transfer.Busy && d.transfer.Submitted })
		capture(stage + "-result")
		if d.transfer.Journal == nil || !strings.Contains(d.nativeReceipt.JSON, "Statements") {
			t.Fatal("missing transaction receipt", d.transfer.Err)
		}
	}
	decimal := "2.00000000000000000001"
	if p.Kind == connections.HighGo || p.Kind == connections.YashanDB {
		decimal = "2.00000000000001"
	}
	success, conflict := "2,"+decimal+",imported 中文\n", "3,1.50,rollback\n1,2.00,duplicate\n4,3.00,not processed\n"
	query := "SELECT N,T FROM " + name + " WHERE ID=2"
	if p.Kind == connections.Access {
		success, conflict = "2,imported 中文\n", "3,rollback\n1,duplicate\n4,not processed\n"
		query = "SELECT [Label] FROM [Records] WHERE [ID]=2"
	}
	importCSV("success", success)
	if !d.transfer.Completed || d.transfer.Uncertain {
		t.Fatal("native file import not confirmed", d.transfer.Err)
	}
	if out, err := l.Execute(ctx, database, query); err != nil || len(out.Sets) != 1 || len(out.Sets[0].Rows) != 1 || len(out.Sets[0].Rows[0]) == 0 || out.Sets[0].Rows[0][len(out.Sets[0].Rows[0])-1].Text != "imported 中文" || p.Kind != connections.Access && out.Sets[0].Rows[0][0].Text != decimal {
		t.Fatal("native imported file lost exact value", err)
	}

	if err := tt.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return !d.transfer.Open && !d.loading })
	importCSV("conflict", conflict)
	if d.transfer.Completed || d.transfer.Uncertain || !strings.Contains(d.transfer.Err, code) {
		t.Fatal("missing rollback diagnostic", d.transfer.Err)
	}
	for i, want := range []string{"rolled_back", "failed", "not_processed"} {
		row, e := d.transfer.Journal.Row(int64(i), false, false)
		if e != nil || row.Status != want {
			t.Fatal("journal status", i, row.Status, e)
		}
	}
	if out, err := l.Execute(ctx, database, "SELECT COUNT(*) FROM "+name); err != nil || out.Sets[0].Rows[0][0].Text != "2" {
		t.Fatal("partial transaction", err)
	}
}
