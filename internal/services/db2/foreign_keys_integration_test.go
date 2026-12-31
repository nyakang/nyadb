package db2

import (
	"context"
	"reflect"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func verifyForeignKeys(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	run := func(sql string) {
		t.Helper()
		if _, err := q.Execute(ctx, "", sql); err != nil {
			t.Fatal(sql, err)
		}
	}
	parent := n.Schema + "P"
	run("CREATE SCHEMA " + parent)
	defer run("DROP SCHEMA " + parent + " RESTRICT")
	run("CREATE TABLE " + parent + `."Ref Table" ("first key" INTEGER NOT NULL, B INTEGER NOT NULL, CONSTRAINT PARENT_U UNIQUE(B, "first key"))`)
	defer run("DROP TABLE " + parent + `."Ref Table"`)
	run(`CREATE TABLE CHILD (ID INTEGER NOT NULL PRIMARY KEY, "key a" INTEGER, B INTEGER,
  CONSTRAINT "FK pair" FOREIGN KEY (B,"key a") REFERENCES ` + parent + `."Ref Table"(B,"first key") ON DELETE SET NULL ON UPDATE RESTRICT,
  CONSTRAINT ITEM FOREIGN KEY (ID) REFERENCES ITEMS(ID) ON DELETE CASCADE ON UPDATE NO ACTION)`)
	defer run("DROP TABLE CHILD")
	check := func(want []contract.StructureForeignKey) {
		t.Helper()
		table, err := s.TableMetadata(ctx, n.Object("table", "CHILD"))
		if err != nil {
			t.Fatal("child structure", err)
		}
		if !reflect.DeepEqual(table.ForeignKeys, want) {
			t.Fatalf("foreign keys: %+v", table.ForeignKeys)
		}
	}
	keys := []contract.StructureForeignKey{
		{Name: "FK pair", ReferencedDatabase: parent, ReferencedTable: "Ref Table", OnDelete: "SET NULL", OnUpdate: "RESTRICT", Columns: []contract.StructureForeignKeyColumn{{Name: "B", ReferencedName: "B", Position: 1}, {Name: "key a", ReferencedName: "first key", Position: 2}}},
		{Name: "ITEM", ReferencedDatabase: n.Schema, ReferencedTable: "ITEMS", OnDelete: "CASCADE", OnUpdate: "NO ACTION", Columns: []contract.StructureForeignKeyColumn{{Name: "ID", ReferencedName: "ID", Position: 1}}},
	}
	check(keys)
	run(`ALTER TABLE CHILD DROP FOREIGN KEY "FK pair"`)
	check(keys[1:])
	run("ALTER TABLE CHILD DROP FOREIGN KEY ITEM")
	check(nil)
}
