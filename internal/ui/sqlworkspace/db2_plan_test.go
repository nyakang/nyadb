package sqlworkspace

import (
	"context"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/queryplan"
)

type db2PlanLease struct {
	testLease
	schema, source string
	calls          int
	err            error
}

func (l *db2PlanLease) ExplainIsolated(_ context.Context, schema, source string) (contract.SQLResult, error) {
	l.schema, l.source = schema, source
	l.calls++
	if l.err != nil {
		return contract.SQLResult{}, l.err
	}
	return contract.SQLResult{Sets: []contract.ResultSet{{Columns: []contract.Column{{Name: "EXPLAIN PLAN"}}, Rows: [][]contract.Cell{{{Kind: contract.Text, Text: `{"version":2}`}}}}}}, nil
}

func TestDb2PlanNeverFallsBackToQueryExecution(t *testing.T) {
	s := New(Dependencies{
		Connected: func(int64) bool { return true },
		PlanParser: func(int64) func(contract.SQLResult) (*contract.ExecutionPlan, error) {
			return func(r contract.SQLResult) (*contract.ExecutionPlan, error) { return queryplan.Parse("db2", r) }
		},
	})
	defer s.CloseAll()
	const query = "VALUES NEXT VALUE FOR s"
	d := s.Open(2, query, 8, "original", false)
	d.commandDialect = "db2"
	s.Executor = func(context.Context, int64, string, string) (contract.SQLResult, error) {
		t.Error("sent plan through ordinary executor")
		return contract.SQLResult{}, nil
	}
	lease := &db2PlanLease{}
	d.lease = &lease.testLease
	s.runSQL(nil, d, "EXPLAIN PLAN FOR "+query, query)
	if d.err == "" || d.loading {
		t.Fatal("no isolated planner")
	}
	d.lease = lease
	original := &contract.SQLResult{Sets: []contract.ResultSet{{Columns: []contract.Column{{Name: "id"}}, Rows: [][]contract.Cell{{{Kind: contract.Integer, Text: "42"}}}}}}
	d.setResult(original)
	d.selection.Add(0)
	s.runSQL(nil, d, "EXPLAIN PLAN FOR "+query, query)
	consumeUntil(t, s, func() bool { return !d.loading })
	if lease.calls != 1 || lease.executions.Load() != 0 || lease.schema != "original" || lease.source != query ||
		d.plan != nil || d.planError == "" || d.result.Sets[0].Rows[0][0].Text != `{"version":2}` {
		t.Fatal("wrong request or discarded raw JSON")
	}
	lease.err = contract.ErrUnsupported
	s.runSQL(nil, d, "EXPLAIN PLAN FOR "+query, query)
	consumeUntil(t, s, func() bool { return !d.loading })
	if d.err == "" || d.result != original || d.selection.Len() != 1 || d.explainReading != nil || d.recoveryNeeded || lease.calls != 2 {
		t.Fatal("failed plan hid original reading or invalidated query lease")
	}
}
