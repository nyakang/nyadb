package schemaagent

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func verifyPGIndexes(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	run := func(sql string) {
		t.Helper()
		if _, e := q.Execute(ctx, n.Schema, sql); e != nil {
			t.Fatal(sql, e)
		}
	}
	name := fmt.Sprintf("nyaidx%d", time.Now().UnixNano())
	target := n.Schema + "." + name
	run("CREATE TABLE " + target + " (id INTEGER PRIMARY KEY, label VARCHAR(60),v INTEGER)")
	defer run("DROP TABLE " + target)
	read := func(want int) []contract.StructureIndex {
		t.Helper()
		table, err := s.TableMetadata(ctx, n.Object("table", name))
		if err != nil {
			t.Fatal("read indexes", err)
		}
		if len(table.Indexes) != want {
			t.Fatalf("index count: %+v", table.Indexes)
		}
		return table.Indexes
	}
	run("CREATE UNIQUE INDEX " + name + "a ON " + target + " (v DESC, id ASC)")
	run("CREATE INDEX " + name + "b ON " + target + " (lower(label))")
	indexes := read(3)
	for _, idx := range indexes {
		if idx.Schema != n.Schema || idx.Type != "btree" {
			t.Fatal("index identity", idx)
		}
	}
	if pk := indexes[0]; !pk.Primary || !pk.Unique || len(pk.Columns) != 1 || pk.Columns[0].Name != "id" {
		t.Fatal("primary", pk)
	}
	if pair := indexes[1]; pair.Primary || !pair.Unique || pair.Name != name+"a" || len(pair.Columns) != 2 || pair.Columns[0] != (contract.StructureIndexColumn{Name: "v", Direction: "DESC", Position: 1}) || pair.Columns[1] != (contract.StructureIndexColumn{Name: "id", Direction: "ASC", Position: 2}) {
		t.Fatal("composite", pair)
	}
	if expr := indexes[2]; expr.Primary || expr.Unique || expr.Name != name+"b" || len(expr.Columns) != 1 || expr.Columns[0].Name != "" || !strings.Contains(expr.Columns[0].Expression, "lower(") || !strings.Contains(expr.Columns[0].Expression, "label") {
		t.Fatal("expression", expr)
	}
	if s.desc.Kind == connections.HighGo {
		run("CREATE INDEX " + name + "c ON " + target + " (id) INCLUDE (label)")
		idx := read(4)[3]
		if len(idx.Columns) != 2 || idx.Columns[0].Included || idx.Columns[1] != (contract.StructureIndexColumn{Name: "label", Included: true, Position: 2}) {
			t.Fatal("included", idx)
		}
		run("DROP INDEX " + target + "c")
	}
	run("DROP INDEX " + target + "a")
	run("DROP INDEX " + target + "b")
	if !read(1)[0].Primary {
		t.Fatal("lost primary")
	}
}
