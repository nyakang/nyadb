package db2

import (
	"context"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func verifyTriggers(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	run := func(sql string) contract.SQLResult {
		t.Helper()
		r, err := q.Execute(ctx, "", sql)
		if err != nil {
			t.Fatal(sql, err)
		}
		return r
	}
	run("CREATE TABLE TARGET (K INTEGER NOT NULL PRIMARY KEY, V VARCHAR(50))")
	defer run("DROP TABLE TARGET")
	run("CREATE VIEW TARGET_V AS SELECT K,V FROM TARGET")
	defer run("DROP VIEW TARGET_V")
	table := n.Object("table", "TARGET")
	view := n.Object("view", "TARGET_V")
	read := func(o contract.ObjectRef, want ...string) {
		t.Helper()
		meta, err := s.TableMetadata(ctx, o)
		if err != nil || len(meta.Definitions) != len(want) {
			t.Fatal("trigger count", o, err)
		}
		for i, src := range want {
			d := meta.Definitions[i]
			if d.Kind != "trigger" || !strings.Contains(src, d.Name) || d.SQL != src {
				t.Fatalf("trigger %q: got %q, want %q", d.Name, d.SQL, src)
			}
		}
	}
	first := ident(n.Schema) + `."A ""mixed"" name"`
	second := ident(n.Schema) + `."B log"`
	instead := ident(n.Schema) + `."Instead"`
	beforeSQL := "CREATE TRIGGER " + first + " NO CASCADE BEFORE INSERT ON " + n.Schema + ".TARGET REFERENCING NEW AS N FOR EACH ROW SET N.V='触发'"
	afterSQL := "CREATE TRIGGER " + second + " AFTER UPDATE ON " + n.Schema + ".TARGET REFERENCING NEW AS N FOR EACH ROW VALUES N.K"
	viewSQL := "CREATE TRIGGER " + instead + " INSTEAD OF INSERT ON " + n.Schema + ".TARGET_V REFERENCING NEW AS N FOR EACH ROW INSERT INTO " + n.Schema + ".TARGET VALUES(N.K,N.V)"
	// Db2 may retain invalid triggers after dropping the target table.
	// Drop each trigger explicitly before its owner is removed.
	active := map[string]bool{}
	defer func() {
		for key := range active {
			run("DROP TRIGGER " + key)
		}
	}()
	create := func(key, sql string) { run(sql); active[key] = true }
	drop := func(key string) { run("DROP TRIGGER " + key); delete(active, key) }
	create(first, beforeSQL)
	create(second, afterSQL)
	create(instead, viewSQL)
	read(table, beforeSQL, afterSQL)
	read(view, viewSQL)
	if run("SELECT COUNT(*) FROM TARGET").Sets[0].Rows[0][0].Text != "0" {
		t.Fatal("browsing executed a trigger")
	}
	run("INSERT INTO TARGET_V VALUES (1,'input')")
	if run("SELECT V FROM TARGET").Sets[0].Rows[0][0].Text != "触发" {
		t.Fatal("trigger not active")
	}
	drop(first)
	read(table, afterSQL)
	drop(instead)
	read(view)
	drop(second)
	read(table)
}
