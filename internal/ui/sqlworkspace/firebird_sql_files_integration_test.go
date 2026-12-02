package sqlworkspace

import (
	"context"
	"encoding/json"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestFirebirdNativeSQLWorkspaceFilesKeepTextReceiptsAndRecovery(t *testing.T) {
	f, c, provider := firebirdSQLSetup(t)
	native, e := provider.OpenManaged(context.Background(), 12120, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer native.Close()
	runtime := EngineRuntime(func(id int64) (contract.Session, error) {
		if id != native.ProfileID() || !native.Alive() {
			return nil, contract.ErrRevoked
		}
		return native, nil
	})
	s := New(Dependencies{Runtime: func() Runtime { return runtime }, Connected: runtime.IsConnected, QueryDialect: func(int64) string { return "firebird" }})
	defer s.CloseAll()
	const editor = "SELECT 'unsaved original SQL';"
	d := s.Open(12120, editor, native.ProfileID(), c.Database, false)
	wait := func(done func() bool) {
		t.Helper()
		until := time.Now().Add(30 * time.Second)
		for !done() && time.Now().Before(until) {
			s.Consume()
			time.Sleep(time.Millisecond)
		}
		s.Consume()
		if !done() {
			t.Fatal("file UI did not settle")
		}
	}
	s.Prepare(d)
	wait(func() bool { return d.prepareResults == nil })
	if d.Error() != "" {
		t.Fatal(d.Error())
	}
	original := d.lease
	run := func(sql string) contract.SQLResult {
		t.Helper()
		v, e := original.Execute(context.Background(), c.Database, sql)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	attachment := run("SELECT CURRENT_CONNECTION FROM RDB$DATABASE").Sets[0].Rows[0][0].Text
	file := filepath.Join(t.TempDir(), "original.sql")
	source := "\uFEFFCREATE TABLE UI_FILE121(ID INTEGER PRIMARY KEY,TXT VARCHAR(80) CHARACTER SET UTF8,RAW VARBINARY(8)); INSERT INTO UI_FILE121 VALUES(1,'original; 中文😀',x'00FF80'); SELECT ID,TXT,RAW FROM UI_FILE121;"
	if e = os.WriteFile(file, []byte(source), 0600); e != nil {
		t.Fatal(e)
	}
	selected, release := make(chan struct{}), make(chan struct{})
	s.SetPersistence(nil, Files{OpenPath: func() (string, error) { close(selected); <-release; return file, nil }, OpenReader: func(p string) (io.ReadCloser, error) { return os.Open(p) }}, nil)
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(); s.View(c, d); s.Modals(c) }, 1280, 800)
	if e = tt.Click(locales.Text("执行 SQL 文件")); e != nil {
		t.Fatal(e)
	}
	select {
	case <-selected:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("file picker callback not invoked")
	}
	s.persistence.files = Files{OpenPath: func() (string, error) { return "wrong.sql", nil }, OpenReader: func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("DROP TABLE UI_FILE121")), nil
	}}
	close(release)
	wait(func() bool { return !d.Loading() })
	if d.Error() != "" || d.Editor.Buffer.String() != editor || d.lease != original || d.Result() == nil || len(d.Result().Steps) != 3 || len(d.Result().Sets) != 1 || len(d.Result().Sets[0].Rows) != 1 || d.Result().Sets[0].Rows[0][1].Text != "original; 中文😀" || string(d.Result().Sets[0].Rows[0][2].Bytes) != string([]byte{0, 255, 128}) {
		t.Fatal("native file changed original document or exact values", d.Error())
	}
	initial := d.Result().NativeJSON
	capture := func(stage string) {
		t.Helper()
		for _, lang := range []string{"en", "zh-Hans"} {
			locale = lang
			tt.Frame()
			if e := tt.Click(locales.Text("原始执行回执")); e != nil {
				t.Fatal(e)
			}
			if s.nativeReceipt == nil || s.nativeReceipt.json != d.Result().NativeJSON {
				t.Fatal("file original receipt replaced")
			}
			if e := tt.Click(locales.Text("关闭")); e != nil {
				t.Fatal(e)
			}
			tt.Frame()
			file, e := os.Create(filepath.Join(f.Directory, lang+"-firebird-sql-file121-"+stage+".png"))
			if e != nil {
				t.Fatal(e)
			}
			e = png.Encode(file, tt.Image())
			file.Close()
			if e != nil {
				t.Fatal(e)
			}
		}
	}
	capture("success")
	if run("SELECT CURRENT_CONNECTION FROM RDB$DATABASE").Sets[0].Rows[0][0].Text != attachment {
		t.Fatal("file changed physical attachment")
	}
	if e = os.WriteFile(file, []byte("INSERT INTO UI_FILE121 VALUES(2,'prefix',x''); INSERT INTO UI_FILE121 VALUES(1,'duplicate',NULL); INSERT INTO UI_FILE121 VALUES(3,'unsent',NULL)"), 0600); e != nil {
		t.Fatal(e)
	}
	s.persistence.files = Files{OpenPath: func() (string, error) { return file, nil }, OpenReader: func(p string) (io.ReadCloser, error) { return os.Open(p) }}
	s.RunFile(d)
	wait(func() bool { return !d.Loading() })
	if d.Error() == "" || d.NeedsRecovery() || d.Editor.Buffer.String() != editor || d.Result() == nil || len(d.Result().Steps) != 3 || d.Result().Steps[0].State != "completed" || d.Result().Steps[2].State != "not_started" {
		t.Fatal("partial original file lost state", d.Error())
	}
	failed := d.Result().NativeJSON
	capture("partial")
	s.DisconnectProfile(native.ProfileID())
	if !d.NeedsRecovery() || d.RecoveryProfile() != native.ProfileID() || d.Editor.Buffer.String() != editor || d.Result() == nil || d.Result().NativeJSON != failed {
		t.Fatal("disconnect lost original file acknowledgement")
	}
	s.Recover(d)
	wait(func() bool { return d.prepareResults == nil })
	if d.Error() != "" || d.NeedsRecovery() || d.Editor.Buffer.String() != editor || d.Result() == nil || d.Result().NativeJSON != failed || d.lease == original {
		t.Fatal("explicit recovery replaced file or replayed editor", d.Error())
	}
	count, e := d.lease.Execute(context.Background(), c.Database, "SELECT COUNT(*) FROM UI_FILE121")
	if e != nil || count.Sets[0].Rows[0][0].Text != "2" {
		t.Fatal("recovery replayed file writes", e)
	}
	capture("recovered")
	evidence := map[string]any{"native_desktop": false, "original_file_callbacks_captured": true, "editor_text_retained": true, "exact_text_binary": true, "original_receipt_viewer": true, "same_physical_file_lease": true, "partial_file_preserves_prefix_and_unsent_suffix": true, "disconnect_receipt_retained": true, "explicit_recovery_no_replay": true, "initial": json.RawMessage(initial), "failed": json.RawMessage(failed)}
	raw, e := json.MarshalIndent(evidence, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.Directory, "sql-workspace-files121.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
