package dataworkspace

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/db2"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/services/driverstore"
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
	state := Session{ProfileID: p.ID, Generation: session.Generation(), Connected: true}
	s := New(Dependencies{Session: func() Session { return state }, Runtime: func() Runtime { return m.Data(p.ID) }})
	d := s.OpenObject(1, m.Namespace(p.ID, "DB2INST1").Object("table", name), session.Capabilities())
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
		if dir := os.Getenv("NYADB_DB2_EVIDENCE"); dir != "" {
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
	if d.page == nil || d.err != "" {
		t.Fatal("native wizard grid", d.err)
	}
	path := filepath.Join(t.TempDir(), "source.csv")
	importCSV := func(stage, rows string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("ID,N,T\n"+rows), 0600); err != nil {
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
				if !tt.HasText("Db2 每个来源最多追加 500 行到已有的可编辑表。每个来源单独提交。") {
					t.Fatal("missing append limits")
				}
			}
		}
		capture(stage + "-review")
		if d.transfer.ContinueOnError || d.transfer.ExtendedInsert || d.transfer.Target != "existing" || d.importDialect != "db2" {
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
	importCSV("success", "2,2.00000000000000000001,imported 中文\n")
	if !d.transfer.Completed || d.transfer.Uncertain {
		t.Fatal("native file import not confirmed", d.transfer.Err)
	}
	if out, err := l.Execute(ctx, "DB2INST1", "SELECT N,T FROM "+name+" WHERE ID=2"); err != nil || len(out.Sets) != 1 || len(out.Sets[0].Rows) != 1 || out.Sets[0].Rows[0][0].Text != "2.00000000000000000001" || out.Sets[0].Rows[0][1].Text != "imported 中文" {
		t.Fatal("native imported file lost exact value", err)
	}

	if err := tt.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return !d.transfer.Open && !d.loading })
	importCSV("conflict", "3,1.50,rollback\n1,2.00,duplicate\n4,3.00,not processed\n")
	if d.transfer.Completed || d.transfer.Uncertain || !strings.Contains(d.transfer.Err, "23505") {
		t.Fatal("missing rollback diagnostic", d.transfer.Err)
	}
	for i, want := range []string{"rolled_back", "failed", "not_processed"} {
		row, e := d.transfer.Journal.Row(int64(i), false, false)
		if e != nil || row.Status != want {
			t.Fatal("journal status", i, row.Status, e)
		}
	}
	if out, err := l.Execute(ctx, "DB2INST1", "SELECT COUNT(*) FROM "+name); err != nil || out.Sets[0].Rows[0][0].Text != "2" {
		t.Fatal("partial transaction", err)
	}
}
