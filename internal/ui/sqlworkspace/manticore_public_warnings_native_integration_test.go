package sqlworkspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestManticoreNativePublicWarningUIOriginalDocumentSnapshotAndRecovery(t *testing.T) {
	f := manticorefixture.Read(t)
	ctx := context.Background()
	m := dbruntime.New()
	dbruntime.RegisterBuiltins(m, nil)
	defer m.Close()
	p := f.Profile(t, 9504)
	native, err := m.ConnectSession(ctx, p, f.Secret())
	if err != nil {
		t.Fatal(err)
	}
	q, err := native.(contract.QueryProvider).ReserveQuery(9505)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	run := func(sql string) contract.SQLResult {
		t.Helper()
		out, e := q.Execute(ctx, "Manticore", sql)
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	table := fmt.Sprintf("nyadb_warning_ui95_%d", time.Now().UnixNano())
	distributed := table + "_distributed"
	run("CREATE TABLE " + table + " (title text,qty integer)")
	run("INSERT INTO " + table + " (id,title,qty) VALUES (1,'original',7)")
	run("CREATE TABLE " + distributed + " type='distributed' local='" + table + "' agent='127.0.0.1:9:absent' agent_connect_timeout='100' agent_query_timeout='100'")
	defer func() {
		s, e := m.Session(p.ID)
		if e != nil {
			t.Error(e)
			return
		}
		q, e := s.(contract.QueryProvider).ReserveQuery(9506)
		if e != nil {
			t.Error(e)
			return
		}
		defer q.Release()
		for _, name := range []string{distributed, table} {
			if _, e = q.Execute(ctx, "Manticore", "DROP TABLE "+name); e != nil {
				t.Error(e)
			}
		}
	}()
	runtime := EngineRuntime(m.Session)
	active := true
	status := ""
	s := New(Dependencies{Runtime: func() Runtime { return runtime }, Connected: runtime.IsConnected, Namespace: m.Namespace, QueryDialect: func(int64) string { return "mysql" }, Active: func(*Document) bool { return active }, Status: func(v string) { status = v }})
	defer s.CloseAll()
	s.persistence.files = Files{SavePath: func(string) (string, error) { return filepath.Join(t.TempDir(), "receipt.json"), nil }, Write: func(path, raw string) error { return os.WriteFile(path, []byte(raw), 0600) }}
	d := s.Open(9504, "SELECT * FROM "+distributed, p.ID, "Manticore", false)
	other := s.Open(9599, "SELECT 'other original document'", p.ID, "Manticore", false)
	shown := d
	s.Prepare(d)
	manticoreSQLWait(t, s, func() bool { return !d.Preparing() })
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	defer i18n.SetLocaleFunc(nil)
	tt := ui.NewTester(func(c *ui.Context) {
		theme.Apply(c)
		s.ConsumeDocuments(c.Services())
		s.Consume()
		s.View(c, shown)
		s.Modals(c)
	}, 1280, 800)
	s.RunAll(nil, d)
	active = false
	shown = other
	status = "other document status"
	until := time.Now().Add(15 * time.Second)
	for len(d.results) == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if len(d.results) != 1 {
		t.Fatal("actual original warning result did not arrive")
	}
	tt.Frame()
	if d.Loading() || d.Result() == nil || d.Result().Steps[0].Warning == "" || other.Result() != nil || status != "other document status" {
		t.Fatal("original SQL diagnostics changed another document or its status")
	}
	active = true
	shown = d
	manticoreSQLWait(t, s, func() bool { return !d.Loading() })
	if d.Error() != "" || d.Result() == nil || d.Result().Steps[0].Warning == "" {
		t.Fatal("public SQL warning not delivered", d.Error())
	}
	original := d.Result().NativeJSON
	warning := d.Result().Steps[0].Warning
	if !s.pinResult(d) {
		t.Fatal(d.Error())
	}
	snapshot := d.snapshots[0].Document
	if snapshot.Result().Steps[0].Warning != warning {
		t.Fatal("snapshot lost original warning")
	}
	for _, language := range []string{"zh-Hans", "en"} {
		i18n.SetLocaleFunc(func() string { return language })
		tt.SetLocale(language)
		tt.Frame()
		if !tt.HasText(sqlWarningNotice()) {
			t.Fatal("visible incomplete-result notice missing", tt.Texts())
		}
		f.Screenshot(t, tt, language+"-sql-original-warning")
		if e := tt.Click(locales.Text("消息")); e != nil {
			t.Fatal(e)
		}
		tt.Frame()
		if !tt.HasText(warning) {
			t.Fatal("original native warning message hidden", tt.Texts())
		}
		f.Screenshot(t, tt, language+"-sql-original-warning-message")
		if e := tt.Click(locales.Text("原始执行回执")); e != nil {
			t.Fatal(e)
		}
		tt.Frame()
		if e := tt.Click(locales.Text("复制完整回执")); e != nil {
			t.Fatal(e)
		}
		if tt.Clipboard() != original {
			t.Fatal("copy reconstructed original diagnostics")
		}
		if e := tt.Click(locales.Text("关闭")); e != nil {
			t.Fatal(e)
		}
	}
	exportPath := filepath.Join(t.TempDir(), "original-warnings.json")
	s.persistence.files.SavePath = func(string) (string, error) { return exportPath, nil }
	s.openNativeReceipt("warnings", original)
	s.exportNativeReceipt()
	waitDocumentIO(t, s)
	raw, err := os.ReadFile(exportPath)
	if err != nil || string(raw) != original {
		t.Fatal("export lost original diagnostics", err)
	}
	s.nativeReceipt = nil
	d.Editor.Buffer.Set("SELECT 123")
	s.RunAll(nil, d)
	manticoreSQLWait(t, s, func() bool { return !d.Loading() })
	if d.Error() != "" || d.Result().Steps[0].Warning != "" || snapshot.Result().NativeJSON != original || snapshot.Result().Steps[0].Warning != warning {
		t.Fatal("clean rerun inherited/repaired original warning", d.Error())
	}
	d.Editor.Buffer.Set("INSERT INTO " + table + " (id,qty) VALUES (999,99)")
	if err = m.Disconnect(p.ID); err != nil {
		t.Fatal(err)
	}
	s.Consume()
	s.ConsumeDocuments(ui.Services{})
	next, err := m.ConnectSession(ctx, p, f.Secret())
	if err != nil {
		t.Fatal(err)
	}
	if next.Generation() <= native.Generation() {
		t.Fatal("recovery generation did not advance")
	}
	// Explicitly discard the original owner; a new document observes the new
	// session. Existing SQL and original snapshot are not submitted by recovery.
	oldSQL := d.Editor.Buffer.String()
	s.Close(d)
	d = s.Open(9505, "SELECT id FROM "+table+" WHERE id=999", p.ID, "Manticore", false)
	shown = d
	s.Prepare(d)
	manticoreSQLWait(t, s, func() bool { return !d.Preparing() })
	s.RunAll(nil, d)
	manticoreSQLWait(t, s, func() bool { return !d.Loading() })
	if d.Error() != "" || len(d.Result().Rows) != 0 || !strings.HasPrefix(oldSQL, "INSERT INTO") {
		t.Fatal("explicit recovery replayed original SQL", d.Error())
	}
	f.Evidence(t, "public-original-warning-ui.json", map[string]any{"original": original, "warning": warning, "generation": native.Generation(), "replacement_generation": next.Generation(), "original_document_only": true, "foreign_document_and_status_unchanged": true, "snapshot_and_export_preserved": true, "explicit_recovery_without_replay": true})
}
