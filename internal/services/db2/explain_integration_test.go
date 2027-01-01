package db2

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/queryplan"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

func verifyDB2Plan(t *testing.T, ctx context.Context, s *Session, schema string, q contract.QueryLease) {
	t.Helper()
	scalar := func(sql string) string {
		t.Helper()
		r, err := q.Execute(ctx, "", sql)
		if err != nil || len(r.Sets) != 1 || len(r.Sets[0].Rows) != 1 {
			t.Fatal("plan control", err)
		}
		return strings.TrimSpace(r.Sets[0].Rows[0][0].Text)
	}
	const count = "SELECT COUNT(*) FROM DB2INST1.EXPLAIN_INSTANCE"
	const handle = "VALUES MON_GET_APPLICATION_HANDLE()"
	before, id := scalar(count), scalar(handle)
	for _, sql := range []string{
		"SELECT LABEL FROM ITEMS WHERE ID=1",
		"VALUES 4273",
		"WITH X AS (SELECT ID FROM ITEMS) SELECT ID FROM X;",
		"SELECT a.ID,b.LABEL FROM ITEMS a JOIN ITEMS b ON a.ID=b.ID ORDER BY b.LABEL",
		"SELECT NEXT VALUE FOR PLAN_CHECK FROM SYSIBM.SYSDUMMY1",
	} {
		r, err := s.ExplainIsolated(ctx, schema, sql)
		if err != nil || !strings.Contains(r.NativeJSON, "requestTag") {
			t.Fatal("explain", err)
		}
		plan, err := queryplan.Parse("db2", r)
		if err != nil || len(plan.Nodes) != 1 || plan.Nodes[0].Label != "RETURN" || len(plan.Nodes[0].Children) == 0 || plan.Nodes[0].Cost == nil {
			t.Fatal("plan", err, r.Sets[0].Rows[0][0].Text)
		}
		if scalar(count) != before {
			t.Fatal("EXPLAIN left persistent rows")
		}
	}
	if _, e := s.ExplainIsolated(ctx, schema, "SELECT * FROM ITEMS; DELETE FROM ITEMS"); e == nil {
		t.Fatal("multiple statements accepted")
	}
	var remote *agentbridge.RemoteError
	if _, e := s.ExplainIsolated(ctx, schema, "SELECT * FROM MISSING_PLAN_ITEM"); !errors.As(e, &remote) {
		t.Fatal("missing native diagnostic", e)
	}
	if scalar(handle) != id || scalar("VALUES CURRENT SCHEMA") != schema || scalar("SELECT COUNT(*) FROM ITEMS") != "1" || scalar(count) != before {
		t.Fatal("explain changed original session or data")
	}
}
