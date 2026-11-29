package firebird

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestFirebirdNativeStandaloneProgramDDLReplay(t *testing.T) {
	f, store, cfg := fixture(t)
	ctx := context.Background()
	s, err := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 10901, cfg, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q, err := s.ReserveQuery(10901)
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
	for _, sql := range []string{
		`CREATE DOMAIN " Domain109" AS VARCHAR(12) CHARACTER SET UTF8 DEFAULT '猫' NOT NULL CHECK (CHAR_LENGTH(VALUE)>0) COLLATE UNICODE_CI_AI`,
		`CREATE TABLE " Table109" (" Value109" NUMERIC(18,4))`,
	} {
		execute(sql)
	}
	longBody := "BEGIN\n" + strings.Repeat("/* original 猫 ' */\n", 520) + "RETURN 12;\nEND"
	names := []struct{ kind, name, sql string }{
		{"procedure", " Proc109", `CREATE PROCEDURE " Proc109"(" domain" " Domain109", "type" TYPE OF " Domain109", "column" TYPE OF COLUMN " Table109"." Value109", "named" VARCHAR(9) CHARACTER SET UTF8 COLLATE UNICODE_CI_AI DEFAULT '猫', "nullable" INTEGER DEFAULT NULL) RETURNS ("out" DECIMAL(38,8), "bytes" VARBINARY(8),"zone" TIMESTAMP WITH TIME ZONE) SQL SECURITY INVOKER AS BEGIN "out"=1;"bytes"=X'00FF';"zone"=CURRENT_TIMESTAMP;SUSPEND;END`},
		{"function", " Fun109", `CREATE FUNCTION " Fun109"(" domain" TYPE OF " Domain109","value" INTEGER DEFAULT 7) RETURNS VARCHAR(19) CHARACTER SET UTF8 COLLATE UNICODE_CI_AI DETERMINISTIC SQL SECURITY DEFINER AS BEGIN RETURN COALESCE(" domain",'猫') || "value";END`},
		{"procedure", "Types109", `CREATE PROCEDURE "Types109"(A DECFLOAT(16),B DECFLOAT(34),C INT128,D NUMERIC(38,8),E BLOB SUB_TYPE TEXT SEGMENT SIZE 80 CHARACTER SET UTF8,F CHAR(7) CHARACTER SET UTF8,G BOOLEAN,H TIME WITH TIME ZONE,I SMALLINT,J INTEGER,K BIGINT,L NUMERIC(4,2),M DECIMAL(9,3),N FLOAT,O DOUBLE PRECISION,P DATE,Q TIME,R TIMESTAMP,S BINARY(4),T BLOB SUB_TYPE BINARY) AS BEGIN END`},
		{"function", "DomainReturn109", `CREATE FUNCTION "DomainReturn109" RETURNS " Domain109" AS BEGIN RETURN '猫';END`},
		{"function", "TypeReturn109", `CREATE FUNCTION "TypeReturn109" RETURNS TYPE OF " Domain109" AS BEGIN RETURN NULL;END`},
		{"function", "ColumnReturn109", `CREATE FUNCTION "ColumnReturn109" RETURNS TYPE OF COLUMN " Table109"." Value109" AS BEGIN RETURN 1.2345;END`},
		{"procedure", "Overrides109", `CREATE PROCEDURE "Overrides109"(A TYPE OF " Domain109" NOT NULL COLLATE UNICODE DEFAULT '猫',B " Domain109" COLLATE UNICODE DEFAULT 'a',C VARCHAR(5) CHARACTER SET UTF8 NOT NULL DEFAULT 'a') RETURNS (O TYPE OF " Domain109" NOT NULL COLLATE UNICODE) AS BEGIN O=A;SUSPEND;END`},
		{"procedure", "Empty109", `CREATE PROCEDURE "Empty109" AS BEGIN END`},
		{"function", "Long109", `CREATE FUNCTION "Long109" RETURNS INTEGER AS ` + longBody},
		{"function", ` '猫".109`, `CREATE FUNCTION " '猫"".109"("arg" INTEGER NOT NULL DEFAULT 2) RETURNS INTEGER NOT NULL AS BEGIN RETURN "arg"+1;END`},
	}
	for _, item := range names {
		execute(item.sql)
	}
	execute(`DECLARE EXTERNAL FUNCTION "External109" INTEGER RETURNS INTEGER BY VALUE ENTRY_POINT 'nyadb_missing' MODULE_NAME 'nyadb_missing'`)
	execute(`CREATE PACKAGE "Package109" AS BEGIN FUNCTION F RETURNS INTEGER; END`)
	execute(`CREATE PACKAGE BODY "Package109" AS BEGIN FUNCTION F RETURNS INTEGER AS BEGIN RETURN 1; END END`)
	objects, err := s.Browse(ctx, s.Namespace(""))
	if err != nil {
		t.Fatal(err)
	}
	original := map[string]contract.DBObject{}
	for _, o := range objects {
		original[o.Ref.Kind+"\x00"+o.Name] = o
	}
	for _, key := range []string{"function\x00\"External109\"", "function\x00\"Package109\".\"F\""} {
		object, ok := original[key]
		if !ok || object.ProgramSource == nil || object.ProgramSource.ReconstructedDDL != nil {
			t.Fatal("external/package declaration fabricated", key)
		}
	}
	for i, item := range names {
		canonical, err := routineName(item.name, "")
		if err != nil {
			t.Fatal(err)
		}
		object, ok := original[item.kind+"\x00"+canonical]
		if !ok || object.ProgramSource == nil || object.ProgramSource.ReconstructedDDL == nil {
			t.Fatalf("missing executable declaration %s: %+v", item.name, object.ProgramSource)
		}
		ddl := *object.ProgramSource.ReconstructedDDL
		if !strings.HasPrefix(ddl, "CREATE "+strings.ToUpper(item.kind)+" "+canonical) || !strings.HasSuffix(ddl, *object.ProgramSource.Body) {
			t.Fatal("declaration source changed", item.name)
		}
		if err = os.WriteFile(filepath.Join(f.Directory, "program109-"+string(rune('a'+i))+".sql"), []byte(ddl), 0600); err != nil {
			t.Fatal(err)
		}
	}
	fn := original["function\x00\" Fun109\""]
	if !strings.Contains(*fn.ProgramSource.ReconstructedDDL, `TYPE OF " Domain109"`) || !strings.Contains(*fn.ProgramSource.ReconstructedDDL, "DETERMINISTIC\nSQL SECURITY DEFINER") {
		t.Fatal("function policy or domain lost")
	}
	proc := original["procedure\x00\" Proc109\""]
	for _, fragment := range []string{`TYPE OF COLUMN " Table109"." Value109"`, `DECIMAL(38,8)`, `DEFAULT NULL`, `COLLATE "UNICODE_CI_AI"`, `SQL SECURITY INVOKER`} {
		if !strings.Contains(*proc.ProgramSource.ReconstructedDDL, fragment) {
			t.Fatal("missing declaration", fragment)
		}
	}
	if *original["function\x00\"Long109\""].ProgramSource.Body != longBody {
		t.Fatal("long body truncated")
	}
	readSnapshot := openNative(t, s.process, true)
	old, err := s.browse(ctx, readSnapshot, s.Namespace(""))
	if err != nil {
		t.Fatal(err)
	}
	execute(`ALTER FUNCTION " Fun109"(" domain" TYPE OF " Domain109","value" INTEGER DEFAULT 9) RETURNS VARCHAR(19) CHARACTER SET UTF8 COLLATE UNICODE_CI_AI DETERMINISTIC SQL SECURITY DEFINER AS BEGIN RETURN COALESCE(" domain",'猫') || "value";END`)
	same, err := s.browse(ctx, readSnapshot, s.Namespace(""))
	if err != nil || !reflect.DeepEqual(old, same) {
		t.Fatal("declarations escaped original metadata transaction", err)
	}
	if _, err = readSnapshot.Close(); err != nil {
		t.Fatal(err)
	}
	fresh, err := s.Browse(ctx, s.Namespace(""))
	if err != nil {
		t.Fatal(err)
	}
	freshDDL := ""
	for _, o := range fresh {
		if o.Ref == fn.Ref && o.ProgramSource != nil && o.ProgramSource.ReconstructedDDL != nil {
			freshDDL = *o.ProgramSource.ReconstructedDDL
		}
	}
	if !strings.Contains(freshDDL, "DEFAULT 9") || !strings.Contains(*fn.ProgramSource.ReconstructedDDL, "DEFAULT 7") {
		t.Fatal("original or fresh declaration replaced")
	}
	execute(strings.Replace(names[1].sql, "CREATE FUNCTION", "ALTER FUNCTION", 1))
	f.evidence(t, "program109.json", map[string]any{"objects": objects, "complete_body_lines": strings.Count(longBody, "\n") + 1, "declarations": len(names), "original_snapshot_across_ddl": true, "default_null_distinct_from_absent": true, "domain_type_of_column_preserved": true, "external_and_package_ddl_unavailable": true})
}
