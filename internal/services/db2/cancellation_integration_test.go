package db2

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

// Observe the wait on the server before canceling. A timer by itself cannot
// distinguish a pre-dispatch cancellation from Statement.cancel on JCC.
func verifyBlockedCancellation(t *testing.T, ctx context.Context, s *Session, observer contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	scalar := func(lease contract.QueryLease, sql string) string {
		t.Helper()
		r, e := lease.Execute(ctx, "", sql)
		if e != nil || len(r.Sets) != 1 || len(r.Sets[0].Rows) != 1 || len(r.Sets[0].Rows[0]) != 1 {
			t.Fatal("cancellation probe", e)
		}
		return strings.TrimSpace(r.Sets[0].Rows[0][0].Text)
	}
	q, err := s.ReserveQuery(4)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	const handleSQL = "VALUES MON_GET_APPLICATION_HANDLE()"
	handle := scalar(q, handleSQL)
	if _, err := strconv.ParseUint(handle, 10, 64); err != nil {
		t.Fatal("application handle", err)
	}
	target := qualified(n.Object("table", "ITEMS"))
	state := "SELECT COUNT(*) FROM " + target + " WHERE ID=1"
	if scalar(observer, state) != "1" {
		t.Fatal("missing lock target")
	}
	locker, _, err := s.runtime.Client.OpenSession(ctx, s.editParams)
	if err != nil {
		t.Fatal("open lock owner", err)
	}
	defer locker.Close()
	if _, err = locker.Call(ctx, "begin_manual_transaction", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	rollback := func() {
		t.Helper()
		if _, e := locker.Call(ctx, "rollback_manual_transaction", map[string]any{}); e != nil {
			t.Fatal("rollback", e)
		}
	}
	pending := true
	defer func() {
		if pending {
			rollback()
		}
	}()
	if _, err = locker.Call(ctx, "execute_query", map[string]any{"sql": "UPDATE " + target + " SET LABEL='holder' WHERE ID=1", "maxRows": 1, "timeoutSecs": 15}); err != nil {
		t.Fatal("hold row lock", err)
	}
	type outcome struct {
		r   contract.SQLResult
		err error
	}
	done := make(chan outcome, 1)
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		result, err := q.Execute(child, "", "DELETE FROM "+target+" WHERE ID=1; DELETE FROM "+target)
		done <- outcome{result, err}
	}()
	deadline := time.Now().Add(12 * time.Second)
	waitSQL := "SELECT COUNT(*) FROM TABLE(MON_GET_APPL_LOCKWAIT(NULL,-2)) W WHERE W.REQ_APPLICATION_HANDLE=" + handle
	for scalar(observer, waitSQL) == "0" {
		select {
		case v := <-done:
			t.Fatal("executor ended before lock wait", v.err)
		case <-time.After(40 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("Db2 did not report a lock wait")
		}
	}
	cancel()
	v := <-done
	if !errors.Is(v.err, context.Canceled) || !errors.Is(v.err, contract.ErrSQLSessionLost) || len(v.r.Steps) != 2 || v.r.Steps[0].State == "completed" || v.r.Steps[1].State != "not_started" {
		t.Fatal("cancelled batch", v.err, v.r.Steps)
	}
	receipts := q.(interface{ OriginalQueryReceipts() []agentbridge.Receipt }).OriginalQueryReceipts()
	if len(receipts) != 1 || !receipts[0].CancellationRequested || !receipts[0].ExecutorAcknowledged || receipts[0].RemoteError == nil {
		t.Fatal("missing original cancellation response", v.err)
	}
	t.Log("Db2 cancelled original executor", v.err)
	if scalar(observer, waitSQL) != "0" {
		t.Fatal("lock wait survived cancellation")
	}
	pending = false
	rollback()
	// The JCC cancellation invalidates this document connection. Its
	// completion must not silently reconnect or revoke sibling documents.
	if !errors.Is(q.(contract.QueryLeaseStatus).CheckQueryLease(), contract.ErrSQLSessionLost) {
		t.Fatal("canceled lease still live")
	}
	retry, e := q.Execute(ctx, "", "DELETE FROM "+target)
	if !errors.Is(e, contract.ErrSQLSessionLost) || len(retry.Steps) != 0 || scalar(observer, state) != "1" {
		t.Fatal("canceled batch replayed", e)
	}
}
