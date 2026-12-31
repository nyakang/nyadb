package db2

import (
	"context"
	"github.com/nyakang/nyadb/internal/db/contract"
	"testing"
)

func verifyIndexes(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	run := func(sql string) {
		t.Helper()
		if _, err := q.Execute(ctx, "", sql); err != nil {
			t.Fatal(sql, err)
		}
	}
	run(`CREATE TABLE PARTS ("A+B" INTEGER NOT NULL, "col-name" VARCHAR(80) NOT NULL, ID INTEGER NOT NULL PRIMARY KEY)`)
	defer run("DROP TABLE PARTS")
	run(`CREATE INDEX "Mix+ed" ON PARTS ("col-name" DESC, "A+B" ASC)`)
	run(`CREATE UNIQUE INDEX "Incl" ON PARTS ("A+B") INCLUDE ("col-name")`)
	run(`CREATE INDEX "Expr" ON PARTS (UPPER("col-name") DESC)`)
	run(`CREATE INDEX "PRIMARY" ON PARTS ("col-name" RANDOM)`)
	read := func() []contract.StructureIndex {
		t.Helper()
		meta, err := s.TableMetadata(ctx, n.Object("table", "PARTS"))
		if err != nil {
			t.Fatal(err)
		}
		return meta.Indexes
	}
	indexes := read()
	if len(indexes) != 5 {
		t.Fatal("index count", indexes)
	}
	for _, idx := range indexes {
		if idx.Type != "REG" || idx.Schema == "" || len(idx.Columns) == 0 {
			t.Fatal(idx)
		}
		for i, c := range idx.Columns {
			if c.Position != int64(i+1) {
				t.Fatal("index position", c)
			}
		}
		c := idx.Columns[0]
		if !idx.Primary && idx.Schema != n.Schema {
			t.Fatal("index schema", idx)
		}
		switch idx.Name {
		case "Mix+ed":
			if idx.Unique || len(idx.Columns) != 2 || c.Name != "col-name" || c.Direction != "DESC" || idx.Columns[1].Name != "A+B" || idx.Columns[1].Direction != "ASC" {
				t.Fatal(idx)
			}
		case "Incl":
			if !idx.Unique || len(idx.Columns) != 2 || c.Name != "A+B" || idx.Columns[1].Name != "col-name" || !idx.Columns[1].Included {
				t.Fatal(idx)
			}
		case "Expr":
			if c.Expression != `UPPER("col-name")` || c.Name != "" || c.Direction != "DESC" {
				t.Fatal(idx)
			}
		case "PRIMARY":
			if idx.Primary || idx.Unique || c.Name != "col-name" || c.Direction != "RANDOM" {
				t.Fatal(idx)
			}
		default:
			if !idx.Primary || !idx.Unique || c.Name != "ID" {
				t.Fatal(idx)
			}
		}
	}
	run(`DROP INDEX "Expr"`)
	if len(read()) != 4 {
		t.Fatal("stale index")
	}
}
