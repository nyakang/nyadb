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

func TestFirebirdNativeIndependentIndexDeclarationsReplay(t *testing.T) {
	f, store, cfg := fixture(t)
	ctx := context.Background()
	s, err := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 11301, cfg, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q, err := s.ReserveQuery(11301)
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
	const table = `CREATE TABLE " Table113"("ID" INTEGER CONSTRAINT "PK113" PRIMARY KEY,"A" INTEGER,"B" VARCHAR(40) CHARACTER SET UTF8,"C" INTEGER,"Off" INTEGER,CONSTRAINT "UQ113" UNIQUE("C"))`
	execute(table)
	predicate := "WHERE\n" + strings.Repeat("/* original 猫 */\n", 520) + `"A">0`
	for _, sql := range []string{
		`CREATE ASCENDING INDEX " Plain113" ON " Table113"("A","B")`,
		`CREATE UNIQUE DESCENDING INDEX "Unique113" ON " Table113"("B","A")`,
		`CREATE INDEX "Partial113" ON " Table113"("A") ` + predicate,
		`CREATE DESCENDING INDEX "Expression113" ON " Table113" COMPUTED BY ("A"+1)`,
		`CREATE UNIQUE INDEX "Combined113" ON " Table113" COMPUTED BY (UPPER("B")) WHERE "A">0`,
		`CREATE INDEX "Inactive113" ON " Table113"("B")`,
		`ALTER INDEX "Inactive113" INACTIVE`,
		`CREATE UNIQUE INDEX "InactiveUnique113" ON " Table113"("Off")`,
		`ALTER INDEX "InactiveUnique113" INACTIVE`,
		`CREATE INDEX "RDB$113" ON " Table113"("A")`,
		`CREATE DESCENDING INDEX " '猫"".113" ON " Table113"("A","C")`,
		"COMMENT ON INDEX \" Plain113\" IS 'original 猫\n''quoted'''",
		`COMMENT ON INDEX "Unique113" IS ''`,
		`COMMENT ON INDEX "PK113" IS 'constraint index comment'`,
	} {
		execute(sql)
	}
	o := s.Namespace("").Object("table", " Table113")
	structure, err := s.TableMetadata(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	declarations, inactive, comments := 0, 0, 0
	for _, def := range structure.Definitions {
		if def.Kind != "INDEX DDL" && def.Kind != "INDEX COMMENT DDL" {
			continue
		}
		if def.Kind == "INDEX DDL" {
			if def.Name == "PK113" || def.Name == "UQ113" {
				t.Fatal("constraint index advertised as independent creation")
			}
			declarations++
			if def.Name == "Partial113" && !strings.Contains(def.SQL, predicate) {
				t.Fatal("long complete index predicate truncated")
			}
		} else {
			comments++
		}
		parts, e := sqltext.SplitFirebird(def.SQL)
		if e != nil || len(parts) == 0 {
			t.Fatal("invalid native index script", def.Name, e)
		}
		if len(parts) == 2 {
			inactive++
		} else if len(parts) != 1 {
			t.Fatal("unexpected index script count", def.Name)
		}
		for _, sql := range parts {
			file := fmt.Sprintf("index113-%02d.sql", len(files))
			if err = os.WriteFile(filepath.Join(f.Directory, file), []byte(sql), 0600); err != nil {
				t.Fatal(err)
			}
			files = append(files, file)
		}
	}
	if declarations != 9 || inactive != 2 || comments != 2 {
		t.Fatal("missing independent declarations or comments", declarations, inactive, comments)
	}
	if err = os.WriteFile(filepath.Join(f.Directory, "index113.files"), []byte(strings.Join(files, "\n")), 0600); err != nil {
		t.Fatal(err)
	}
	original := openNative(t, s.process, true)
	old, err := s.structure(ctx, original, o)
	if err != nil {
		t.Fatal(err)
	}
	execute(`ALTER INDEX " Plain113" INACTIVE`)
	same, err := s.structure(ctx, original, o)
	if err != nil || !reflect.DeepEqual(old, same) {
		t.Fatal("index declaration escaped original snapshot", err)
	}
	if _, err = original.Close(); err != nil {
		t.Fatal(err)
	}
	fresh, err := s.TableMetadata(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	changed := false
	for _, def := range fresh.Definitions {
		if def.Kind == "INDEX DDL" && def.Name == " Plain113" {
			changed = strings.Contains(def.SQL, `ALTER INDEX " Plain113" INACTIVE`)
		}
	}
	if !changed {
		t.Fatal("fresh inactive index state missing")
	}
	execute(`ALTER INDEX " Plain113" ACTIVE`)
	f.evidence(t, "index113.json", map[string]any{"structure": structure, "independent_declarations": declarations, "inactive_scripts": inactive, "comments": comments, "statements": len(files), "predicate_lines": strings.Count(predicate, "\n") + 1, "original_snapshot_across_ddl": true, "constraint_indexes_not_independent": true, "reserved_prefix_index_retained": true, "empty_comment_normalizes_to_null": true})
}
