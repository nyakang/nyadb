package firebird

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestFirebirdNativeSQLFileCancellationAndOriginalProcessLoss(t *testing.T) {
	f, store, c := fixture(t)
	ctx := context.Background()
	provider := Provider{Store: store, Started: f.started}
	original, err := provider.OpenManaged(ctx, 12102, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close()
	q, err := original.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	files := q.(contract.QueryFileLease)
	observerProcess := startNative(t, f, store, c)
	observer := openNative(t, observerProcess, false)
	nativeSQL(t, observer, "CREATE TABLE FILE_LIFE121(ID INTEGER PRIMARY KEY,TXT VARCHAR(40))")
	r, err := q.Execute(ctx, c.Database, "SELECT CURRENT_CONNECTION FROM RDB$DATABASE")
	if err != nil {
		t.Fatal(err)
	}
	attachment := r.Sets[0].Rows[0][0].Text
	type completion struct {
		result contract.SQLResult
		err    error
	}
	run := func(request context.Context, source string) <-chan completion {
		done := make(chan completion, 1)
		go func() {
			out, e := files.ExecuteFile(request, c.Database, strings.NewReader(source))
			done <- completion{out, e}
		}()
		return done
	}
	observed := func() {
		t.Helper()
		until := time.Now().Add(15 * time.Second)
		for time.Now().Before(until) {
			if nativeScalar(t, observer, "SELECT COUNT(*) FROM MON$STATEMENTS WHERE MON$ATTACHMENT_ID="+attachment+" AND MON$STATE=1 AND MON$SQL_TEXT STARTING WITH 'EXECUTE BLOCK'") == "1" {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("original file executor never observed active")
	}
	settle := func(done <-chan completion) completion {
		t.Helper()
		select {
		case out := <-done:
			return out
		case <-time.After(30 * time.Second):
			t.Fatal("original file executor did not settle")
			return completion{}
		}
	}
	source := "INSERT INTO FILE_LIFE121 VALUES(1,'cancel prefix'); SET TERM ^ ; EXECUTE BLOCK AS DECLARE VARIABLE I BIGINT; BEGIN INSERT INTO FILE_LIFE121 VALUES(2,'unconfirmed'); I=0; WHILE(1=1) DO I=I+1; END^ SET TERM ; ^ INSERT INTO FILE_LIFE121 VALUES(3,'unsent')"
	request, cancel := context.WithCancel(ctx)
	defer cancel()
	done := run(request, source)
	observed()
	cancel()
	canceled := settle(done)
	var receipts []writeReceipt
	if !errors.Is(canceled.err, context.Canceled) || len(canceled.result.Steps) != 3 || canceled.result.Steps[0].State != "completed" || canceled.result.Steps[2].State != "not_started" || json.Unmarshal([]byte(canceled.result.NativeJSON), &receipts) != nil || len(receipts) != 2 || !receipts[1].Receipt.Dispatched || !receipts[1].Receipt.ExecutorAcknowledged || !receipts[1].Receipt.CancellationRequested || !json.Valid(receipts[1].Original) {
		t.Fatal("file cancellation lost original acknowledged execution", canceled.err, canceled.result.Steps)
	}
	if nativeScalar(t, observer, "SELECT COUNT(*) FROM FILE_LIFE121") != "1" {
		t.Fatal("canceled file replayed or continued its suffix")
	}
	r, err = q.Execute(ctx, c.Database, "SELECT CURRENT_CONNECTION FROM RDB$DATABASE")
	if err != nil || r.Sets[0].Rows[0][0].Text != attachment {
		t.Fatal("acknowledged cancellation replaced original attachment", err)
	}
	lossSource := "INSERT INTO FILE_LIFE121 VALUES(11,'loss prefix'); SET TERM ^ ; EXECUTE BLOCK AS DECLARE VARIABLE I BIGINT; BEGIN INSERT INTO FILE_LIFE121 VALUES(12,'unconfirmed'); I=0; WHILE(1=1) DO I=I+1; END^ SET TERM ; ^ INSERT INTO FILE_LIFE121 VALUES(13,'unsent')"
	done = run(ctx, lossSource)
	observed()
	process, e := os.FindProcess(original.PID())
	if e != nil {
		t.Fatal(e)
	}
	if e = process.Kill(); e != nil {
		t.Fatal(e)
	}
	lost := settle(done)
	if !errors.Is(lost.err, contract.ErrSQLSessionLost) || len(lost.result.Steps) != 3 || lost.result.Steps[0].State != "completed" || lost.result.Steps[1].State != "uncertain" || lost.result.Steps[2].State != "not_started" || json.Unmarshal([]byte(lost.result.NativeJSON), &receipts) != nil || len(receipts) != 2 || !receipts[1].Receipt.Dispatched || receipts[1].Receipt.ExecutorAcknowledged || len(receipts[1].Original) != 0 && string(receipts[1].Original) != "null" {
		t.Fatal("process loss fabricated a file receipt or replayed suffix", lost.err, lost.result.Steps)
	}
	if out, e := files.ExecuteFile(ctx, c.Database, strings.NewReader(lossSource)); !errors.Is(e, contract.ErrSQLSessionLost) || len(out.Steps) != 0 || out.NativeJSON != "" {
		t.Fatal("lost file auto recovered or reused old receipt", e)
	}
	original.Close()
	fresh, e := provider.OpenManaged(ctx, 12102, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer fresh.Close()
	replacement, e := fresh.ReserveQuery(1)
	if e != nil {
		t.Fatal(e)
	}
	defer replacement.Release()
	state, e := replacement.Execute(ctx, c.Database, "SELECT CURRENT_CONNECTION FROM RDB$DATABASE; SELECT ID FROM FILE_LIFE121 ORDER BY ID")
	if e != nil || state.Sets[0].Rows[0][0].Text == attachment || len(state.Sets[1].Rows) != 2 || state.Sets[1].Rows[0][0].Text != "1" || state.Sets[1].Rows[1][0].Text != "11" {
		t.Fatal("explicit recovery reused executor or replayed file", e)
	}
	f.evidence(t, "sql-file-lifecycle121.json", map[string]any{"original_attachment": attachment, "cancel_observed_in_server": true, "loss_observed_in_server": true, "canceled": canceled.result, "lost": lost.result, "explicit_recovery_no_replay": true, "loss_remains_uncertain": true})
}
