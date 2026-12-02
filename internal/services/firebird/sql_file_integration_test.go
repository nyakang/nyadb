package firebird

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

type brokenSQLFile121 struct{ read bool }

func (r *brokenSQLFile121) Read(p []byte) (int, error) {
	if r.read {
		return 0, errors.New("private source details")
	}
	r.read = true
	return copy(p, "INSERT INTO FILE121 VALUES(90,'must not run');"), nil
}

func TestFirebirdNativeSQLFilesOriginalStatementsReceiptsAndBounds(t *testing.T) {
	f, store, c := fixture(t)
	s, err := (Provider{Store: store, Started: f.started}).OpenManaged(context.Background(), 12101, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q, err := s.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	files := q.(contract.QueryFileLease)
	ctx := context.Background()
	query := func(sql string) contract.SQLResult {
		t.Helper()
		r, e := q.Execute(ctx, c.Database, sql)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	attachment := query("SELECT CURRENT_CONNECTION FROM RDB$DATABASE").Sets[0].Rows[0][0].Text
	const source = "\uFEFFCREATE TABLE FILE121(ID INTEGER PRIMARY KEY,TXT VARCHAR(80) CHARACTER SET UTF8);\nSET TERM ^ ;\nCREATE PROCEDURE FILE_PROC121(X INTEGER) RETURNS(Y INTEGER) AS BEGIN Y=CASE WHEN X>0 THEN X+1 ELSE 0 END; SUSPEND; END^\nSET TERM ; ^\nINSERT INTO FILE121 VALUES(1,'original; 中文😀'); /* native ; */ SELECT Y FROM FILE_PROC121(41);"
	r, err := files.ExecuteFile(ctx, c.Database, strings.NewReader(source))
	if err != nil || len(r.Steps) != 4 || r.AffectedRows != 1 || len(r.Sets) != 1 || r.Sets[0].Rows[0][0].Text != "42" {
		t.Fatal("original PSQL file boundaries or result", err, r.Steps)
	}
	var receipts []writeReceipt
	if json.Unmarshal([]byte(r.NativeJSON), &receipts) != nil || len(receipts) != 4 {
		t.Fatal("file lost original receipts")
	}
	for _, v := range receipts {
		if !controlQuery121(v) {
			t.Fatal("file step lacks original acknowledgement")
		}
	}
	saved := r.NativeJSON
	if query("SELECT CURRENT_CONNECTION FROM RDB$DATABASE").Sets[0].Rows[0][0].Text != attachment {
		t.Fatal("file replaced original executor")
	}
	for _, input := range []struct {
		name   string
		reader io.Reader
		want   error
	}{
		{"read_failure", &brokenSQLFile121{}, ErrSQLFileRead},
		{"over_limit", strings.NewReader("INSERT INTO FILE121 VALUES(91,'unsent');" + strings.Repeat(" ", sqltext.FirebirdMaxSourceBytes)), agentbridge.ErrLimit},
		{"invalid_utf8", strings.NewReader("INSERT INTO FILE121 VALUES(92,'unsent');\xff"), nil},
		{"incomplete", strings.NewReader("INSERT INTO FILE121 VALUES(93,'unsent'); SELECT '"), nil},
	} {
		out, e := files.ExecuteFile(ctx, c.Database, input.reader)
		if e == nil || input.want != nil && !errors.Is(e, input.want) || len(out.Steps) != 0 || out.NativeJSON != "" || strings.Contains(e.Error(), "private source details") {
			t.Fatal("file validation dispatched a prefix or disclosed read details", input.name, e)
		}
	}
	if query("SELECT COUNT(*) FROM FILE121 WHERE ID>=90").Sets[0].Rows[0][0].Text != "0" {
		t.Fatal("invalid file wrote prefix")
	}
	partial, e := files.ExecuteFile(ctx, c.Database, strings.NewReader("INSERT INTO FILE121 VALUES(2,'prefix'); INSERT INTO FILE121 VALUES(1,'duplicate'); INSERT INTO FILE121 VALUES(3,'unsent')"))
	if e == nil || len(partial.Steps) != 3 || partial.Steps[0].State != "completed" || partial.Steps[1].Error == "" || partial.Steps[2].State != "not_started" || json.Unmarshal([]byte(partial.NativeJSON), &receipts) != nil || len(receipts) != 2 || receipts[1].Receipt.RemoteError == nil {
		t.Fatal("partial file changed original execution states", e)
	}
	if rows := query("SELECT ID FROM FILE121 ORDER BY ID").Sets[0].Rows; len(rows) != 2 || rows[1][0].Text != "2" {
		t.Fatal("file was replayed, implicitly rolled back or continued past failure")
	}
	if r.NativeJSON != saved {
		t.Fatal("later file changed original result receipt")
	}
	commit, e := files.ExecuteFile(ctx, c.Database, strings.NewReader("COMMIT; SELECT CURRENT_CONNECTION FROM RDB$DATABASE"))
	var commitError *agentbridge.RemoteError
	if !errors.As(e, &commitError) || commitError.SQLState != "2D000" || len(commit.Steps) != 2 || commit.Steps[1].State != "not_started" {
		t.Fatal("native auto-commit COMMIT rejection was hidden or suffix executed", e)
	}
	if query("SELECT CURRENT_CONNECTION FROM RDB$DATABASE").Sets[0].Rows[0][0].Text != attachment {
		t.Fatal("rejected native commit replaced file attachment")
	}
	dead, cancel := context.WithCancel(ctx)
	cancel()
	if out, e := files.ExecuteFile(dead, c.Database, strings.NewReader("INSERT INTO FILE121 VALUES(94,'cancelled')")); !errors.Is(e, context.Canceled) || out.NativeJSON != "" {
		t.Fatal("cancelled file dispatched", e)
	}
	q.Release()
	if _, e = files.ExecuteFile(ctx, c.Database, strings.NewReader("INSERT INTO FILE121 VALUES(95,'closed')")); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal("closed file lease admitted", e)
	}
	f.evidence(t, "sql-files121.json", map[string]any{"original_file": source, "initial": r, "partial": partial, "original_attachment": attachment, "bounded_read_before_dispatch": true, "read_error_sanitized": true, "PSQL_terminators_and_BOM": true, "no_implicit_transaction_or_replay": true, "cancelled_and_closed_files_rejected": true})
}

func controlQuery121(r writeReceipt) bool {
	return r.Receipt.Dispatched && r.Receipt.ExecutorAcknowledged && r.Receipt.RemoteError == nil && json.Valid(r.Original)
}
