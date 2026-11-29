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

func TestFirebirdNativeExactProgramCatalogSources(t *testing.T) {
	f, store, cfg := fixture(t)
	ctx := context.Background()
	s, err := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 10801, cfg, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q, err := s.ReserveQuery(10801)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	execute := func(sql string) contract.SQLResult {
		t.Helper()
		r, e := q.Execute(ctx, cfg.Database, sql)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	longBody := "BEGIN\n" + strings.Repeat("/* original 猫 ' */\n", 520) + "RETURN 12;\nEND"
	header := `BEGIN FUNCTION "F" RETURNS INTEGER; PROCEDURE "Q" RETURNS (N INTEGER); END`
	body := `BEGIN FUNCTION "F" RETURNS INTEGER AS BEGIN RETURN 21; END PROCEDURE "Q" RETURNS (N INTEGER) AS BEGIN N=22; SUSPEND; END END`
	for _, sql := range []string{
		`CREATE FUNCTION "P108.F" RETURNS INTEGER AS BEGIN RETURN 11; END`,
		`CREATE FUNCTION " F108" RETURNS INTEGER AS ` + longBody,
		`CREATE FUNCTION "F108" RETURNS INTEGER AS BEGIN RETURN 13; END`,
		`CREATE FUNCTION "Invoker108" RETURNS INTEGER SQL SECURITY INVOKER AS BEGIN RETURN 31; END`,
		`CREATE FUNCTION "Definer108" RETURNS INTEGER SQL SECURITY DEFINER AS BEGIN RETURN 32; END`,
		`CREATE PACKAGE "HeaderOnly108" AS BEGIN FUNCTION "Pending" RETURNS INTEGER; END`,
		`CREATE FUNCTION "P108"".F" RETURNS INTEGER AS BEGIN RETURN 14; END`,
		`CREATE PACKAGE "P108" AS ` + header,
		`CREATE PACKAGE BODY "P108" AS ` + body,
		`CREATE PACKAGE "P108.F" AS BEGIN FUNCTION "F" RETURNS INTEGER; END`,
		`CREATE PACKAGE BODY "P108.F" AS BEGIN FUNCTION "F" RETURNS INTEGER AS BEGIN RETURN 23; END END`,
		`CREATE PROCEDURE " P108"(" x" INTEGER DEFAULT 3) RETURNS (" y" INTEGER) AS BEGIN " y"=" x"+1;SUSPEND;END`,
		`CREATE TABLE " T108" ("ID" INTEGER)`,
		`CREATE TRIGGER " T108_BEFORE" FOR " T108" ACTIVE BEFORE INSERT OR UPDATE POSITION 7 AS BEGIN NEW."ID"=9; END`,
		`CREATE TRIGGER "CONNECT108" INACTIVE ON CONNECT POSITION 3 AS BEGIN END`,
		`CREATE VIEW " V108" AS SELECT "ID" AS " V" FROM " T108"`,
		`CREATE INDEX " Index108" ON " T108"("ID")`,
		`DECLARE EXTERNAL FUNCTION "UDF108" INTEGER RETURNS INTEGER BY VALUE ENTRY_POINT 'nyadb_missing' MODULE_NAME 'nyadb_missing'`,
	} {
		execute(sql)
	}
	read := func() []contract.DBObject {
		t.Helper()
		v, e := s.Browse(ctx, s.Namespace(""))
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	index := func(objects []contract.DBObject) map[string]contract.DBObject {
		m := map[string]contract.DBObject{}
		for _, o := range objects {
			key := o.Ref.Kind + "\x00" + o.Name
			if _, exists := m[key]; exists {
				t.Fatal("aliased identity", key)
			}
			m[key] = o
		}
		return m
	}
	objects := read()
	by := index(objects)
	find := func(kind, name string) contract.DBObject {
		t.Helper()
		o, ok := by[kind+"\x00"+name]
		if !ok {
			t.Fatal("missing exact program", kind, name)
		}
		return o
	}
	for name, want := range map[string]string{`"P108.F"`: "11", `" F108"`: "12", `"F108"`: "13", `"P108"".F"`: "14", `"P108"."F"`: "21", `"P108.F"."F"`: "23"} {
		o := find("function", name)
		if o.Ref != s.Namespace("").Object("function", name) || o.ProgramSource == nil {
			t.Fatal("qualified native source", name)
		}
		r := execute("SELECT " + name + "() FROM RDB$DATABASE")
		if len(r.Sets) != 1 || len(r.Sets[0].Rows) != 1 || r.Sets[0].Rows[0][0].Text != want {
			t.Fatal("distinct function result", name, r)
		}
	}
	for name, want := range map[string]string{`" P108"`: "4", `"P108"."Q"`: "22"} {
		find("procedure", name)
		r := execute("SELECT * FROM " + name)
		if len(r.Sets) != 1 || len(r.Sets[0].Rows) != 1 || r.Sets[0].Rows[0][0].Text != want {
			t.Fatal("distinct procedure result", name, r)
		}
	}
	if find("function", `"Invoker108"`).SQLSecurity != "INVOKER" || find("function", `"Definer108"`).SQLSecurity != "DEFINER" || find("function", `"F108"`).SQLSecurity != "" {
		t.Fatal("explicit versus inherited security policy")
	}
	headerOnly := find("package", "HeaderOnly108")
	if headerOnly.ProgramSource.Header == nil || headerOnly.ProgramSource.Body != nil {
		t.Fatal("missing package body fabricated")
	}
	long := find("function", `" F108"`)
	if long.ProgramSource.Body == nil || *long.ProgramSource.Body != longBody || long.Definition != longBody {
		t.Fatal("full original stored body")
	}
	pack := find("package", "P108")
	if pack.ProgramSource.Header == nil || *pack.ProgramSource.Header != header || pack.ProgramSource.Body == nil || *pack.ProgramSource.Body != body {
		t.Fatal("separate complete package source")
	}
	for _, kind := range []string{"function", "procedure"} {
		name := `"P108"."F"`
		if kind == "procedure" {
			name = `"P108"."Q"`
		}
		o := find(kind, name)
		if o.ParentObject != pack.Ref || o.ProgramSource.Owner != pack.Ref || !sameEnclosingSource(o.ProgramSource, pack.ProgramSource) {
			t.Fatal("member source attributed to wrong owner", name)
		}
	}
	udf := find("function", `"UDF108"`)
	if udf.ProgramSource.Body != nil || udf.ProgramSource.ExternalModule != "nyadb_missing" || udf.ProgramSource.ExternalEntryPoint != "nyadb_missing" || udf.Definition != "" {
		t.Fatal("external declaration fabricated stored body")
	}
	trigger := find("trigger", " T108_BEFORE")
	if trigger.ParentObject != s.Namespace("").Object("table", " T108") || trigger.Status != "ACTIVE" || trigger.ProgramSource.Body == nil || *trigger.ProgramSource.Body != `AS BEGIN NEW."ID"=9; END` {
		t.Fatal("trigger source/owner alias")
	}
	if find("trigger", "CONNECT108").Status != "INACTIVE" || find("index", " Index108").ParentObject != trigger.ParentObject {
		t.Fatal("inactive trigger or index parent")
	}
	view := find("view", " V108")
	if view.Definition != `SELECT "ID" AS " V" FROM " T108"` {
		t.Fatal("view source changed")
	}
	structure, err := s.TableMetadata(ctx, view.Ref)
	if err != nil {
		t.Fatal(err)
	}
	viewSource := ""
	for _, d := range structure.Definitions {
		if d.Kind == "VIEW QUERY" {
			viewSource = d.SQL
		}
	}
	if viewSource != view.Definition {
		t.Fatal("structure view source missing")
	}
	// Export stored fragments for independent native all-byte comparisons. The
	// enclosing package can replay with its own stored declarations; individual
	// stored bodies are deliberately not advertised as complete CREATE DDL.
	for name, text := range map[string]string{"long": longBody, "package-header": header, "package-body": body, "trigger": *trigger.ProgramSource.Body, "view": view.Definition, "procedure": *find("procedure", `" P108"`).ProgramSource.Body} {
		if err = os.WriteFile(filepath.Join(f.Directory, "program108-"+name+".sql"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	original := openNative(t, s.process, true)
	old, err := s.browse(ctx, original, s.Namespace(""))
	if err != nil {
		t.Fatal(err)
	}
	execute(`ALTER FUNCTION "F108" RETURNS INTEGER AS BEGIN RETURN 99; END`)
	same, err := s.browse(ctx, original, s.Namespace(""))
	if err != nil || !reflect.DeepEqual(old, same) {
		t.Fatal("original program metadata transaction changed", err)
	}
	if _, err = original.Close(); err != nil {
		t.Fatal(err)
	}
	fresh := index(read())
	if fresh["function\x00\"F108\""].Definition != "BEGIN RETURN 99; END" {
		t.Fatal("fresh program source stale")
	}
	execute(`ALTER FUNCTION "F108" RETURNS INTEGER AS BEGIN RETURN 13; END`)
	f.evidence(t, "program108.json", map[string]any{"objects": objects, "complete_body_lines": strings.Count(longBody, "\n") + 1, "canonical_quoted_component_identity": true, "package_member_source_owner": true, "external_metadata_without_execution": true, "native_distinct_calls": true, "original_snapshot_across_ddl": true, "stored_fragments_not_complete_routine_ddl": true, "view_structure_source": viewSource})
	t.Log(fmt.Sprintf("verified %d original catalog objects", len(objects)))
}

func sameEnclosingSource(member, owner *contract.ProgramSource) bool {
	if member == nil || owner == nil {
		return member == owner
	}
	expected := *owner
	expected.ReconstructedDDL = nil
	return reflect.DeepEqual(member, &expected)
}
