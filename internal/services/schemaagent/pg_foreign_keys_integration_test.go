package schemaagent

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func verifyPGForeignKeys(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	run := func(sql string) {
		t.Helper()
		if _, e := q.Execute(ctx, n.Schema, sql); e != nil {
			t.Fatal(sql, e)
		}
	}
	name := fmt.Sprintf("nyafk%d", time.Now().UnixNano())
	child := n.Schema + "." + name
	parent := name + ".refpair"
	run("CREATE SCHEMA " + name)
	defer run("DROP SCHEMA " + name)
	run("CREATE TABLE " + parent + " (a INTEGER,b INTEGER,PRIMARY KEY(a,b))")
	defer run("DROP TABLE " + parent)
	run("CREATE TABLE " + child + " (id INTEGER PRIMARY KEY, x INTEGER,y INTEGER,z INTEGER, CONSTRAINT fk_pair FOREIGN KEY(y,x) REFERENCES " + parent + "(b,a) ON UPDATE CASCADE ON DELETE SET NULL, CONSTRAINT fk_self FOREIGN KEY(z) REFERENCES " + child + "(id) ON DELETE RESTRICT)")
	defer run("DROP TABLE " + child)
	check := func(want []contract.StructureForeignKey) {
		t.Helper()
		table, err := s.TableMetadata(ctx, n.Object("table", name))
		if err != nil {
			t.Fatal("read references", err)
		}
		if !reflect.DeepEqual(table.ForeignKeys, want) {
			t.Fatalf("foreign keys: %+v", table.ForeignKeys)
		}
	}
	keys := []contract.StructureForeignKey{
		{Name: "fk_pair", ReferencedDatabase: n.Catalog + " / " + name, ReferencedTable: "refpair", OnUpdate: "CASCADE", OnDelete: "SET NULL", Columns: []contract.StructureForeignKeyColumn{{Name: "y", ReferencedName: "b", Position: 1}, {Name: "x", ReferencedName: "a", Position: 2}}},
		{Name: "fk_self", ReferencedDatabase: n.Catalog + " / " + n.Schema, ReferencedTable: name, OnUpdate: "NO ACTION", OnDelete: "RESTRICT", Columns: []contract.StructureForeignKeyColumn{{Name: "z", ReferencedName: "id", Position: 1}}},
	}
	check(keys)
	run("ALTER TABLE " + child + " DROP CONSTRAINT fk_pair")
	check(keys[1:])
	run("ALTER TABLE " + child + " DROP CONSTRAINT fk_self")
	check(nil)
}
