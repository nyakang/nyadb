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
	"github.com/nyakang/nyadb/internal/db/sqltext"
)

func TestFirebirdNativePackageAndViewDeclarationsReplay(t *testing.T) {
	f, store, cfg := fixture(t)
	ctx := context.Background()
	s, err := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 11101, cfg, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q, err := s.ReserveQuery(11101)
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
	execute(`CREATE TABLE " Table111"(" ID" INTEGER," Text" VARCHAR(20) CHARACTER SET UTF8)`)
	header := `BEGIN FUNCTION "F"(X INTEGER DEFAULT 3) RETURNS INTEGER; PROCEDURE "Q" RETURNS (N INTEGER); END`
	body := "BEGIN\n" + strings.Repeat("/* package original 猫 */\n", 520) + `FUNCTION "F"(X INTEGER) RETURNS INTEGER AS BEGIN RETURN X+1;END PROCEDURE "Q" RETURNS (N INTEGER) AS BEGIN N=7;SUSPEND;END END`
	names := []struct{ kind, name, sql string }{
		{"package", " Package111", `CREATE PACKAGE " Package111" SQL SECURITY INVOKER AS ` + header},
		{"package", "HeaderOnly111", `CREATE PACKAGE "HeaderOnly111" SQL SECURITY DEFINER AS BEGIN FUNCTION "F" RETURNS INTEGER; END`},
		{"package", `P'猫".111`, `CREATE PACKAGE "P'猫"".111" AS BEGIN FUNCTION "F" RETURNS INTEGER; END`},
		{"view", " View111", `CREATE VIEW " View111"(" Alias111"," 文本111") AS SELECT " ID"," Text" FROM " Table111" WHERE " ID">0 WITH CHECK OPTION`},
		{"view", `V'猫".111`, `CREATE VIEW "V'猫"".111"(" ID","Text") AS SELECT " ID"," Text" FROM " Table111"`},
		{"view", "LongView111", `CREATE VIEW "LongView111"(" Value") AS SELECT ` + strings.Repeat("/* view original 猫 */\n", 520) + `" ID" FROM " Table111"`},
	}
	for _, item := range names {
		execute(item.sql)
	}
	execute(`CREATE PACKAGE BODY " Package111" AS ` + body)
	execute(`CREATE PACKAGE BODY "P'猫"".111" AS BEGIN FUNCTION "F" RETURNS INTEGER AS BEGIN RETURN 9;END END`)
	objects, err := s.Browse(ctx, s.Namespace(""))
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]contract.DBObject{}
	for _, o := range objects {
		by[o.Ref.Kind+"\x00"+o.Name] = o
	}
	var statements []string
	for i, item := range names {
		o, ok := by[item.kind+"\x00"+item.name]
		if !ok || o.ProgramSource == nil || o.ProgramSource.ReconstructedDDL == nil {
			t.Fatal("missing creation SQL", item.kind, item.name)
		}
		script := *o.ProgramSource.ReconstructedDDL
		parts, e := sqltext.SplitFirebird(script)
		if e != nil {
			t.Fatal(e)
		}
		count := 1
		if item.kind == "package" && o.ProgramSource.Body != nil {
			count = 2
		}
		if len(parts) != count {
			t.Fatal("compound package boundary", item.name, len(parts))
		}
		for j, part := range parts {
			filename := fmt.Sprintf("package-view111-%d-%d.sql", i, j)
			statements = append(statements, filename)
			if err = os.WriteFile(filepath.Join(f.Directory, filename), []byte(part), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if item.kind == "view" {
			if o.ProgramSource.Body == nil || *o.ProgramSource.Body != o.Definition || !strings.HasSuffix(script, o.Definition) {
				t.Fatal("view query changed")
			}
			structure, e := s.TableMetadata(ctx, o.Ref)
			if e != nil {
				t.Fatal("view structure", item.name, e)
			}
			querySeen, ddlSeen := false, false
			for _, def := range structure.Definitions {
				if def.Kind == "VIEW QUERY" {
					querySeen = def.SQL == o.Definition
				}
				if def.Kind == "VIEW DDL" {
					ddlSeen = def.SQL == script
				}
			}
			if !querySeen || !ddlSeen {
				t.Fatal("structure original query and complete view declaration")
			}
		}
	}
	pack := by["package\x00 Package111"]
	if *pack.ProgramSource.Header != header || *pack.ProgramSource.Body != body || !strings.Contains(*pack.ProgramSource.ReconstructedDDL, "SQL SECURITY INVOKER") {
		t.Fatal("complete original package source")
	}
	for _, name := range []string{`" Package111"."F"`, `" Package111"."Q"`} {
		kind := "function"
		if strings.HasSuffix(name, `."Q"`) {
			kind = "procedure"
		}
		o, ok := by[kind+"\x00"+name]
		if !ok || o.ProgramSource.Owner != pack.Ref || o.ProgramSource.ReconstructedDDL != nil {
			t.Fatal("enclosing package SQL attributed to member")
		}
	}
	if by["package\x00HeaderOnly111"].ProgramSource.Body != nil {
		t.Fatal("missing body fabricated")
	}
	original := openNative(t, s.process, true)
	old, err := s.browse(ctx, original, s.Namespace(""))
	if err != nil {
		t.Fatal(err)
	}
	execute(`ALTER VIEW " View111"(" Changed111"," 文本111") AS SELECT " ID"," Text" FROM " Table111" WHERE " ID">5 WITH CHECK OPTION`)
	execute(`RECREATE PACKAGE BODY "P'猫"".111" AS BEGIN FUNCTION "F" RETURNS INTEGER AS BEGIN RETURN 19;END END`)
	same, err := s.browse(ctx, original, s.Namespace(""))
	if err != nil || !reflect.DeepEqual(old, same) {
		t.Fatal("package/view source escaped original snapshot", err)
	}
	if _, err = original.Close(); err != nil {
		t.Fatal(err)
	}
	fresh, err := s.Browse(ctx, s.Namespace(""))
	if err != nil {
		t.Fatal(err)
	}
	viewChanged, packageChanged := false, false
	for _, o := range fresh {
		if o.Ref == by["view\x00 View111"].Ref {
			viewChanged = strings.Contains(*o.ProgramSource.ReconstructedDDL, `" Changed111"`) && strings.Contains(*o.ProgramSource.Body, `>5 WITH CHECK OPTION`)
		}
		if o.Ref == by["package\x00P'猫\".111"].Ref {
			packageChanged = strings.Contains(*o.ProgramSource.ReconstructedDDL, "RETURN 19")
		}
	}
	if !viewChanged || !packageChanged {
		t.Fatal("fresh original metadata not reflected")
	}
	execute(strings.Replace(names[3].sql, "CREATE VIEW", "ALTER VIEW", 1))
	execute(`RECREATE PACKAGE BODY "P'猫"".111" AS BEGIN FUNCTION "F" RETURNS INTEGER AS BEGIN RETURN 9;END END`)
	if err = os.WriteFile(filepath.Join(f.Directory, "package-view111.files"), []byte(strings.Join(statements, "\n")), 0600); err != nil {
		t.Fatal(err)
	}
	f.evidence(t, "package-view111.json", map[string]any{"objects": objects, "creation_statements": len(statements), "package_body_lines": strings.Count(body, "\n") + 1, "explicit_view_columns": true, "check_option_retained": true, "package_member_creation_unavailable": true, "header_only_preserves_absence": true, "original_snapshot_across_ddl": true, "fresh_metadata_changed": true})
}
