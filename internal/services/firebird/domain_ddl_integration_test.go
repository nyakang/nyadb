package firebird

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/sqltext"
)

func TestFirebirdNativeDomainDependenciesReplay(t *testing.T) {
	f, store, cfg := fixture(t)
	ctx := context.Background()
	s, err := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 11501, cfg, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q, err := s.ReserveQuery(11501)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	execute := func(sql string) {
		t.Helper()
		if _, e := q.Execute(ctx, cfg.Database, sql); e != nil {
			t.Fatal(sql, e)
		}
	}
	check := "CHECK(\n" + strings.Repeat("/* original 猫 */\n", 520) + "CHAR_LENGTH(VALUE)>0)"
	for _, sql := range []string{
		`CREATE DOMAIN " Text115" AS VARCHAR(12) CHARACTER SET UTF8 DEFAULT '猫' NOT NULL ` + check + ` COLLATE UNICODE_CI_AI`,
		`CREATE DOMAIN "Array115" AS INTEGER[-2:2,3:4]`,
		`CREATE DOMAIN "Null115" AS INTEGER DEFAULT NULL`,
		`CREATE DOMAIN "Empty115" AS VARCHAR(10) CHARACTER SET UTF8 DEFAULT ''`,
		`CREATE DOMAIN "Numeric115" AS NUMERIC(18,4) DEFAULT 1.25 CHECK(VALUE>=0)`,
		`CREATE DOMAIN "Binary115" AS VARBINARY(8)`,
		`CREATE DOMAIN "Blob115" AS BLOB SUB_TYPE TEXT SEGMENT SIZE 120 CHARACTER SET UTF8`,
		`CREATE DOMAIN "Int128115" AS INT128 DEFAULT 123456789012345678901234567890`,
		`CREATE DOMAIN "Decfloat115" AS DECFLOAT(34) DEFAULT 1.25`,
		`CREATE DOMAIN "Timezone115" AS TIMESTAMP WITH TIME ZONE`,
		`CREATE DOMAIN " '猫"".115" AS INTEGER DEFAULT 7 NOT NULL CHECK(VALUE>0)`,
		`COMMENT ON DOMAIN " Text115" IS ` + sqltext.Literal(" original '猫'\ncomment  "),
		`COMMENT ON DOMAIN "Empty115" IS ''`,
		`COMMENT ON DOMAIN "Numeric115" IS '   '`,
		`CREATE TABLE "DomainTable115"("ID" INTEGER PRIMARY KEY,A " Text115",B "Array115",C "Numeric115",D "Empty115",E "Null115",F "Blob115",G "Binary115",H "Int128115",I "Decfloat115",J "Timezone115",K " '猫"".115",L " Text115" DEFAULT 'override' COLLATE UNICODE)`,
	} {
		execute(sql)
	}
	object := s.Namespace("").Object("table", "DomainTable115")
	structure, err := s.TableMetadata(ctx, object)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	domains := map[string]string{}
	comments := 0
	for _, def := range structure.Definitions {
		if def.Kind != "DOMAIN DDL" && def.Kind != "DOMAIN COMMENT DDL" && def.Kind != "TABLE DDL" {
			continue
		}
		if def.Kind == "DOMAIN DDL" {
			if _, exists := domains[def.Name]; exists {
				t.Fatal("repeated domain dependency")
			}
			domains[def.Name] = def.SQL
		}
		if def.Kind == "DOMAIN COMMENT DDL" {
			comments++
		}
		file := fmt.Sprintf("domain115-%02d.sql", len(files))
		if err = os.WriteFile(filepath.Join(f.Directory, file), []byte(def.SQL), 0600); err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	if len(domains) != 11 || comments != 2 || len(files) != 14 || !strings.Contains(domains[" Text115"], check) {
		t.Fatal("complete domain dependency scripts", len(domains), comments, len(files))
	}
	if err = os.WriteFile(filepath.Join(f.Directory, "domain115.files"), []byte(strings.Join(files, "\n")), 0600); err != nil {
		t.Fatal(err)
	}
	original := openNative(t, s.process, true)
	old, err := s.structure(ctx, original, object)
	if err != nil {
		t.Fatal(err)
	}
	execute(`ALTER DOMAIN "Numeric115" SET DEFAULT 9.5`)
	execute(`COMMENT ON DOMAIN "Numeric115" IS 'fresh  '`)
	same, err := s.structure(ctx, original, object)
	if err != nil || !reflect.DeepEqual(old, same) {
		t.Fatal("domain source escaped original snapshot", err)
	}
	if _, err = original.Close(); err != nil {
		t.Fatal(err)
	}
	fresh, err := s.TableMetadata(ctx, object)
	if err != nil {
		t.Fatal(err)
	}
	changed := false
	for _, def := range fresh.Definitions {
		if def.Kind == "DOMAIN DDL" && def.Name == "Numeric115" {
			changed = strings.Contains(def.SQL, "DEFAULT 9.5")
		}
	}
	if !changed {
		t.Fatal("domain default not refreshed")
	}
	execute(`ALTER DOMAIN "Numeric115" SET DEFAULT 1.25`)
	execute(`COMMENT ON DOMAIN "Numeric115" IS '   '`)
	f.evidence(t, "domain115.json", map[string]any{"structure": structure, "domains": len(domains), "comments": comments, "statements": len(files), "complete_check_lines": strings.Count(check, "\n") + 1, "repeated_domain_deduplicated": true, "native_array_bounds": true, "domain_column_overrides_separate": true, "original_snapshot_across_ddl": true, "native_empty_comment_absence": true})
}
