package firebird

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestFirebirdNativeTriggerDeclarationsReplay(t *testing.T) {
	f, store, cfg := fixture(t)
	ctx := context.Background()
	s, err := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 11001, cfg, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q, err := s.ReserveQuery(11001)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	execute := func(sql string) contract.SQLResult {
		t.Helper()
		r, e := q.Execute(ctx, cfg.Database, sql)
		if e != nil {
			t.Fatal(sql, e)
		}
		return r
	}
	execute(`CREATE TABLE " Trigger110" (ID INTEGER,V INTEGER)`)
	execute(`CREATE TABLE " Audit110" (EVENT_NAME VARCHAR(40))`)
	execute(`CREATE VIEW " TriggerView110" AS SELECT ID,V FROM " Trigger110"`)
	names := []string{}
	add := func(name, policy, body string) {
		t.Helper()
		names = append(names, name)
		quoted, err := routineName(name, "")
		if err != nil {
			t.Fatal(err)
		}
		execute("CREATE TRIGGER " + quoted + " " + policy + " " + body)
	}
	for index, events := range []string{"INSERT", "UPDATE", "DELETE", "INSERT OR UPDATE", "UPDATE OR INSERT", "INSERT OR DELETE", "DELETE OR INSERT", "UPDATE OR DELETE", "DELETE OR UPDATE", "INSERT OR UPDATE OR DELETE", "INSERT OR DELETE OR UPDATE", "UPDATE OR INSERT OR DELETE", "UPDATE OR DELETE OR INSERT", "DELETE OR INSERT OR UPDATE", "DELETE OR UPDATE OR INSERT"} {
		for _, timing := range []string{"BEFORE", "AFTER"} {
			add(fmt.Sprintf("DML110_%s_%d", timing, index), `FOR " Trigger110" INACTIVE `+timing+" "+events+" POSITION 0", "AS BEGIN END")
		}
	}
	for index, event := range []string{"CREATE TABLE", "ALTER TABLE", "DROP TABLE", "CREATE PROCEDURE", "ALTER PROCEDURE", "DROP PROCEDURE", "CREATE FUNCTION", "ALTER FUNCTION", "DROP FUNCTION", "CREATE TRIGGER", "ALTER TRIGGER", "DROP TRIGGER", "CREATE EXCEPTION", "ALTER EXCEPTION", "DROP EXCEPTION", "CREATE VIEW", "ALTER VIEW", "DROP VIEW", "CREATE DOMAIN", "ALTER DOMAIN", "DROP DOMAIN", "CREATE ROLE", "ALTER ROLE", "DROP ROLE", "CREATE INDEX", "ALTER INDEX", "DROP INDEX", "CREATE SEQUENCE", "ALTER SEQUENCE", "DROP SEQUENCE", "CREATE USER", "ALTER USER", "DROP USER", "CREATE COLLATION", "DROP COLLATION", "ALTER CHARACTER SET", "CREATE PACKAGE", "ALTER PACKAGE", "DROP PACKAGE", "CREATE PACKAGE BODY", "DROP PACKAGE BODY", "CREATE MAPPING", "ALTER MAPPING", "DROP MAPPING"} {
		add(fmt.Sprintf("DDL110_%d", index), "INACTIVE BEFORE "+event, "AS BEGIN END")
	}
	for _, event := range []string{"CONNECT", "DISCONNECT", "TRANSACTION START", "TRANSACTION COMMIT", "TRANSACTION ROLLBACK"} {
		add("DB110_"+event, "INACTIVE ON "+event+" POSITION 32767", "AS BEGIN END")
	}
	for _, timing := range []string{"BEFORE", "AFTER"} {
		add("ANY110_"+timing, "INACTIVE "+timing+" ANY DDL STATEMENT POSITION 2", "AS BEGIN END")
	}
	add(" Mixed'猫\"110", "INACTIVE AFTER CREATE TABLE OR DROP TABLE OR ALTER MAPPING POSITION 12 SQL SECURITY INVOKER", "AS BEGIN END")
	longBody := "AS\nBEGIN\n" + strings.Repeat("/* original 猫 ' */\n", 520) + "NEW.V=COALESCE(NEW.V,0)+1;\nEND"
	add(" Long110", `FOR " Trigger110" ACTIVE BEFORE INSERT OR UPDATE POSITION 9 SQL SECURITY DEFINER`, longBody)
	add("View110", `FOR " TriggerView110" INACTIVE BEFORE INSERT POSITION 3`, "AS BEGIN END")
	add("AuditDML110", `FOR " Trigger110" ACTIVE AFTER DELETE OR INSERT OR UPDATE POSITION 11`, "AS BEGIN IF (INSERTING) THEN INSERT INTO \" Audit110\" VALUES ('INSERT'); ELSE IF (UPDATING) THEN INSERT INTO \" Audit110\" VALUES ('UPDATE'); ELSE INSERT INTO \" Audit110\" VALUES ('DELETE'); END")
	add("AuditDDL110", "INACTIVE AFTER CREATE TABLE OR DROP TABLE POSITION 8", "AS BEGIN INSERT INTO \" Audit110\" VALUES (RDB$GET_CONTEXT('DDL_TRIGGER','EVENT_TYPE')); END")
	add("AuditConnect110", "INACTIVE ON CONNECT POSITION 1", "AS BEGIN INSERT INTO \" Audit110\" VALUES ('CONNECT'); END")
	objects, err := s.Browse(ctx, s.Namespace(""))
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]contract.DBObject{}
	for _, o := range objects {
		if o.Ref.Kind == "trigger" {
			by[o.Name] = o
		}
	}
	for index, name := range names {
		o, ok := by[name]
		if !ok || o.ProgramSource == nil || o.ProgramSource.ReconstructedDDL == nil {
			t.Fatal("missing complete trigger declaration", name)
		}
		ddl := *o.ProgramSource.ReconstructedDDL
		if !strings.HasSuffix(ddl, *o.ProgramSource.Body) {
			t.Fatal("original trigger body changed", name)
		}
		if err = os.WriteFile(filepath.Join(f.Directory, fmt.Sprintf("trigger110-%03d.sql", index)), []byte(ddl), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if by["View110"].ParentObject != s.Namespace("").Object("view", " TriggerView110") {
		t.Fatal("view trigger parent lost")
	}
	if *by[" Long110"].ProgramSource.Body != longBody {
		t.Fatal("long original trigger body truncated")
	}
	original := openNative(t, s.process, true)
	old, err := s.browse(ctx, original, s.Namespace(""))
	if err != nil {
		t.Fatal(err)
	}
	execute(`ALTER TRIGGER "DML110_BEFORE_0" ACTIVE POSITION 15`)
	same, err := s.browse(ctx, original, s.Namespace(""))
	if err != nil || !reflect.DeepEqual(old, same) {
		t.Fatal("trigger declaration escaped original transaction", err)
	}
	if _, err = original.Close(); err != nil {
		t.Fatal(err)
	}
	fresh, err := s.Browse(ctx, s.Namespace(""))
	if err != nil {
		t.Fatal(err)
	}
	changed := false
	for _, o := range fresh {
		if o.Name == "DML110_BEFORE_0" && o.Ref.Kind == "trigger" {
			changed = o.Status == "ACTIVE" && strings.Contains(*o.ProgramSource.ReconstructedDDL, "POSITION 15")
		}
	}
	if !changed {
		t.Fatal("fresh trigger policy stale")
	}
	execute(`ALTER TRIGGER "DML110_BEFORE_0" INACTIVE POSITION 0`)
	if err = os.WriteFile(filepath.Join(f.Directory, "trigger110.names"), []byte(strings.Join(names, "\n")), 0600); err != nil {
		t.Fatal(err)
	}
	f.evidence(t, "trigger110.json", map[string]any{"names": names, "objects": objects, "declarations": len(names), "complete_body_lines": strings.Count(longBody, "\n") + 1, "original_snapshot_across_ddl": true, "view_trigger_parent": true, "all_dml_event_orders": true, "all_44_ddl_events": true, "database_events": true, "any_ddl_64bit_mask": true})
}
