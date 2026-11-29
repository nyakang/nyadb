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

func TestFirebirdNativeSparseColumnsAndCompleteCommentsReplay(t *testing.T) {
	f, store, cfg := fixture(t)
	ctx := context.Background()
	s, err := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 11401, cfg, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q, err := s.ReserveQuery(11401)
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
	long := " original '猫'\n" + strings.Repeat("complete comment\n", 520) + "tail  "
	for _, sql := range []string{
		`CREATE TABLE " Table114"("ID" INTEGER CONSTRAINT "PK114" PRIMARY KEY,"Gone" INTEGER,"Value" INTEGER DEFAULT 4," '猫"".114" VARCHAR(20) CHARACTER SET UTF8)`,
		`COMMENT ON TABLE " Table114" IS ` + sqltext.Literal(long),
		`COMMENT ON COLUMN " Table114"."ID" IS ''`,
		`COMMENT ON COLUMN " Table114"."Value" IS ` + sqltext.Literal(" leading 'field' 猫\ntrailing  "),
		`COMMENT ON COLUMN " Table114"." '猫"".114" IS '   '`,
		`ALTER TABLE " Table114" DROP "Gone"`,
		`INSERT INTO " Table114"("ID"," '猫"".114") VALUES(1,'猫')`,
		`CREATE VIEW " View114"(" Alias114","ID") AS SELECT "Value","ID" FROM " Table114"`,
		`COMMENT ON VIEW " View114" IS 'view original  '`,
		`COMMENT ON COLUMN " View114"." Alias114" IS 'alias original  '`,
	} {
		execute(sql)
	}
	page, err := s.DataReads().Loader(ctx, s.profileID, cfg.Database, " Table114", 0, 10)
	if err != nil || len(page.Rows) != 1 || len(page.Rows[0]) != 3 || page.Rows[0][1].Value.Text != "4" || page.Rows[0][2].Value.Text != "猫" || page.Editable == nil || !*page.Editable {
		t.Fatal("sparse native table data unavailable", page, err)
	}
	full, err := s.DataReads().RowReader(ctx, s.profileID, cfg.Database, " Table114", *page.RowRefs[0])
	if err != nil || full.Values["Value"].Text != "4" || full.Values[` '猫".114`].Text != "猫" {
		t.Fatal("sparse full row identity", full, err)
	}
	saved, err := s.DataEdits().Saver(ctx, s.profileID, cfg.Database, " Table114", []contract.DataEdit{{Kind: "update", Original: full.Snapshot, Values: map[string]contract.DataValue{"Value": {Kind: contract.Integer, Text: "8"}}}})
	if err != nil || saved == nil || !saved.CommitConfirmed || saved.Applied != 1 {
		t.Fatal("sparse optimistic update", saved, err)
	}
	if execute(`SELECT "Value" FROM " Table114" WHERE "ID"=1`).Sets[0].Rows[0][0].Text != "8" {
		t.Fatal("sparse save wrote wrong column")
	}
	execute(`UPDATE " Table114" SET "Value"=4 WHERE "ID"=1`)
	var files []string
	structures := map[string]*contract.TableStructure{}
	for _, item := range []struct{ kind, name string }{{"table", " Table114"}, {"view", " View114"}} {
		v, e := s.TableMetadata(ctx, s.Namespace("").Object(item.kind, item.name))
		if e != nil {
			t.Fatal(item.name, e)
		}
		structures[item.name] = v
		if item.kind == "table" {
			if len(v.Columns) != 3 || v.Columns[0].Position != 1 || v.Columns[1].Position != 3 || v.Columns[2].Position != 4 {
				t.Fatal("native sparse positions lost", v.Columns)
			}
			if v.Comment != long || v.Columns[1].Comment != " leading 'field' 猫\ntrailing  " || v.Columns[2].Comment != "   " {
				t.Fatal("complete original comments lost")
			}
		}
		for _, d := range v.Definitions {
			if d.Kind != "TABLE DDL" && d.Kind != "VIEW DDL" && !strings.HasSuffix(d.Kind, "COMMENT DDL") {
				continue
			}
			if d.Kind == "COLUMN COMMENT DDL" && d.Name == "ID" {
				t.Fatal("native NULL comment became empty declaration")
			}
			name := fmt.Sprintf("comment114-%02d.sql", len(files))
			if e = os.WriteFile(filepath.Join(f.Directory, name), []byte(d.SQL), 0600); e != nil {
				t.Fatal(e)
			}
			files = append(files, name)
		}
	}
	if len(files) != 7 {
		t.Fatal("complete creation/comment statements", len(files))
	}
	if err = os.WriteFile(filepath.Join(f.Directory, "comment114.files"), []byte(strings.Join(files, "\n")), 0600); err != nil {
		t.Fatal(err)
	}
	o := s.Namespace("").Object("table", " Table114")
	original := openNative(t, s.process, true)
	before, err := s.structure(ctx, original, o)
	if err != nil {
		t.Fatal(err)
	}
	execute(`COMMENT ON COLUMN " Table114"."Value" IS 'fresh source  '`)
	execute(`ALTER TABLE " Table114" ADD "Added" INTEGER`)
	execute(`ALTER TABLE " Table114" ALTER "Added" POSITION 1`)
	after, err := s.structure(ctx, original, o)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("comments/positions escaped original snapshot", err)
	}
	if _, err = original.Close(); err != nil {
		t.Fatal(err)
	}
	fresh, err := s.TableMetadata(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if len(fresh.Columns) != 4 || fresh.Columns[0].Name != "Added" || fresh.Columns[2].Comment != "fresh source  " {
		t.Fatal("fresh comments/order missing", fresh.Columns)
	}
	execute(`ALTER TABLE " Table114" DROP "Added"`)
	execute(`COMMENT ON COLUMN " Table114"."Value" IS ` + sqltext.Literal(" leading 'field' 猫\ntrailing  "))
	f.evidence(t, "comment114.json", map[string]any{"structures": structures, "statements": len(files), "complete_comment_lines": strings.Count(long, "\n") + 1, "native_sparse_positions": true, "exact_trailing_whitespace": true, "empty_normalizes_to_null": true, "original_snapshot_across_ddl": true, "fresh_reordered_columns": true, "sparse_data_reads_and_optimistic_edit": true})
}
