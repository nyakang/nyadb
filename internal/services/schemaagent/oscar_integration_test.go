package schemaagent

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func verifyOscarMetadata(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	for _, schema := range []string{"PUBLIC", n.Schema} {
		result, err := q.Execute(ctx, schema, "SELECT CURRENT_SCHEMA,CURRENT_DATABASE")
		if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || len(result.Sets[0].Columns) != 2 || result.Sets[0].Rows[0][0].Text != schema || result.Sets[0].Rows[0][1].Text != n.Catalog {
			t.Fatal("OSCAR schema selection", schema, err)
		}
	}
	run := func(stmt string) {
		t.Helper()
		if _, err := q.Execute(ctx, n.Schema, stmt); err != nil {
			t.Fatal("OSCAR fixture SQL", err)
		}
	}
	prefix := fmt.Sprintf("NYA%d", time.Now().UnixNano())
	other := prefix + "XA"
	run("CREATE TABLE " + n.Schema + "." + other + " (ID INTEGER PRIMARY KEY, OTHER INTEGER)")
	defer run("DROP TABLE " + n.Schema + "." + other)
	for _, suffix := range []string{"_A", "%A"} {
		name := prefix + suffix
		target := quote(n.Schema) + "." + quote(name)
		run("CREATE TABLE " + target + " (ID INTEGER PRIMARY KEY,LABEL VARCHAR(40))")
		defer run("DROP TABLE " + target)
		table, err := s.TableMetadata(ctx, n.Object("table", name))
		if err != nil || len(table.Columns) != 2 || table.Columns[0].Key != "PRI" || table.Columns[1].Name != "LABEL" || len(table.Indexes) != 1 || !strings.Contains(table.Definition, "CREATE TABLE "+target+" (") || strings.Contains(table.Definition, "OTHER") || strings.Contains(table.Definition, other) {
			t.Fatal("OSCAR mixed JDBC wildcard matches", suffix, err)
		}
	}
}
