package shell

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/ui/sqlworkspace"
)

// The picker is injected. Read the file from disk and use the original
// workbench document, connection, and physical query lease.
func verifyManagedSQLFile(t *testing.T, s *State, tt *ui.Tester, wait func(func() bool), source string) {
	t.Helper()
	q := s.currentTab().query
	before := q.Editor.Buffer.String()
	path := filepath.Join(t.TempDir(), "sample.sql")
	if err := os.WriteFile(path, []byte("\ufeff"+source), 0600); err != nil {
		t.Fatal(err)
	}
	s.SetSQLPersistence(nil, sqlworkspace.Files{
		OpenPath:   func() (string, error) { return path, nil },
		OpenReader: func(file string) (io.ReadCloser, error) { return os.Open(file) },
	}, nil)
	tt.Frame()
	if err := tt.Click("执行 SQL 文件"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return !q.Loading() })
	r := q.Result()
	if q.Error() != "" || q.Editor.Buffer.String() != before || r == nil || len(r.Steps) != 2 || len(r.Sets) != 2 || len(r.Sets[1].Rows) != 1 || len(r.Sets[1].Columns) != 1 || r.Sets[1].Rows[0][0].Text != "4273" {
		t.Fatal("SQL file changed the editor or lost a result", q.Error())
	}
	if err := tt.Click("结果 2"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("4273") {
		t.Fatal("second result not displayed")
	}
}
