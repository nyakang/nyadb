package schemaagent

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func verifyPGTriggers(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	run := func(sql string) contract.SQLResult {
		t.Helper()
		result, e := q.Execute(ctx, n.Schema, sql)
		if e != nil {
			t.Fatal(sql, e)
		}
		return result
	}
	name := fmt.Sprintf("nyatrig%d", time.Now().UnixNano())
	target := n.Schema + "." + name
	fn := target + "fn()"
	run("CREATE FUNCTION " + fn + " RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.label := '触发'; RETURN NEW; END $$")
	defer run("DROP FUNCTION " + fn)
	run("CREATE TABLE " + target + " (id INTEGER PRIMARY KEY, label VARCHAR(40), parentid INTEGER REFERENCES " + target + "(id))")
	defer run("DROP TABLE " + target)
	run("CREATE VIEW " + target + "v AS SELECT id,label FROM " + target)
	defer run("DROP VIEW " + target + "v")
	table, view := n.Object("table", name), n.Object("view", name+"v")
	read := func(o contract.ObjectRef, want ...string) {
		t.Helper()
		meta, err := s.TableMetadata(ctx, o)
		if err != nil {
			t.Fatal("read triggers", err)
		}
		if len(meta.Definitions) != len(want) {
			t.Fatal("trigger count", meta.Definitions)
		}
		for i, fragment := range want {
			d := meta.Definitions[i]
			if d.Kind != "trigger" || d.Name != strings.Fields(fragment)[0] || !strings.Contains(d.SQL, fragment) || !strings.Contains(d.SQL, o.Name) || !strings.Contains(d.SQL, name+"fn") {
				t.Fatal("source", d)
			}
		}
	}
	read(table)
	run("CREATE TRIGGER keep_label BEFORE INSERT ON " + target + " FOR EACH ROW EXECUTE PROCEDURE " + fn)
	run("CREATE TRIGGER log_update AFTER UPDATE ON " + target + " FOR EACH ROW EXECUTE PROCEDURE " + fn)
	run("CREATE TRIGGER view_insert INSTEAD OF INSERT ON " + target + "v FOR EACH ROW EXECUTE PROCEDURE " + fn)
	read(table, "keep_label BEFORE INSERT", "log_update AFTER UPDATE")
	read(view, "view_insert INSTEAD OF INSERT")
	if run("SELECT COUNT(*) FROM " + target).Sets[0].Rows[0][0].Text != "0" {
		t.Fatal("read executed trigger")
	}
	run("INSERT INTO " + target + " VALUES (1,'test',NULL)")
	if run("SELECT label FROM " + target).Sets[0].Rows[0][0].Text != "触发" {
		t.Fatal("trigger not active")
	}
	run("DROP TRIGGER keep_label ON " + target)
	read(table, "log_update AFTER UPDATE")
	run("DROP TRIGGER view_insert ON " + target + "v")
	read(view)
}
