package schemaagent

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

func verifyPGCancel(t *testing.T, ctx context.Context, s *Session, observer contract.QueryLease, schema string) {
	t.Helper()
	q, err := s.ReserveQuery(3)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	scalar := func(l contract.QueryLease, sql string) string {
		t.Helper()
		r, e := l.Execute(ctx, schema, sql)
		if e != nil || len(r.Sets) != 1 || len(r.Sets[0].Rows) != 1 || len(r.Sets[0].Rows[0]) != 1 {
			t.Fatal("cancel probe", e)
		}
		return r.Sets[0].Rows[0][0].Text
	}
	pidSQL := "SELECT CAST(pg_catalog.pg_backend_pid() AS VARCHAR(40))"
	pid := scalar(q, pidSQL)
	if _, err := strconv.ParseUint(pid, 10, 64); err != nil {
		t.Fatal("invalid fixture pid", err)
	}
	watch := "SELECT COUNT(*) FROM pg_catalog.pg_stat_activity WHERE pid=" + pid + " AND state='active' AND query LIKE '%pg_sleep%'"
	type outcome struct {
		result contract.SQLResult
		err    error
	}
	done := make(chan outcome, 1)
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		result, e := q.Execute(child, schema, "SELECT pg_catalog.pg_sleep(20); SELECT 2")
		done <- outcome{result, e}
	}()
	deadline := time.Now().Add(12 * time.Second)
	for scalar(observer, watch) == "0" {
		select {
		case v := <-done:
			t.Fatal("sleep ended before server observation", v.err)
		case <-time.After(60 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("no active query")
		}
	}
	cancel()
	v := <-done
	if !errors.Is(v.err, context.Canceled) || len(v.result.Steps) != 2 || v.result.Steps[0].State == "completed" || v.result.Steps[1].State != "not_started" {
		t.Fatal("cancellation result", v.err, v.result.Steps)
	}
	receipts := q.(interface{ OriginalQueryReceipts() []agentbridge.Receipt }).OriginalQueryReceipts()
	if len(receipts) != 1 || !receipts[0].CancellationRequested || !receipts[0].ExecutorAcknowledged || receipts[0].RemoteError == nil {
		t.Fatal("original cancellation not acknowledged", v.err)
	}
	t.Log("cancel disposition", receipts[0].RemoteError.SessionDisposition, v.err)
	if scalar(observer, watch) != "0" {
		t.Fatal("query still active")
	}
	if errors.Is(v.err, contract.ErrSQLSessionLost) {
		fresh, e := q.Replace()
		if e != nil {
			t.Fatal(e)
		}
		defer fresh.Release()
		if scalar(fresh, "SELECT 1") != "1" {
			t.Fatal("explicit recovery")
		}
	} else if scalar(q, pidSQL) != pid {
		t.Fatal("unexpected reconnect")
	}
}
