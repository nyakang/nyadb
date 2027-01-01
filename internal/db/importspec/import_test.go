package importspec_test

import (
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/importspec"
)

func TestEngineInferenceKeepsExactNumericAndBinaryTargets(t *testing.T) {
	source := []contract.DataImportColumn{{Name: "number", Type: "DECIMAL(65,30)"}, {Name: "bytes", Type: "LONGBLOB"}, {Name: "id", Type: "BIGINT"}}
	for _, engine := range []string{"sqlite", "postgresql", "kwdb"} {
		cols := importspec.AdaptInference(engine, source)
		want := "TEXT"
		if engine == "postgresql" || engine == "kwdb" {
			want = "NUMERIC"
		}
		if cols[0].Type != want || source[0].Type != "DECIMAL(65,30)" {
			t.Fatal(cols, source)
		}
		meta, err := importspec.Columns(engine, cols)
		if err != nil || meta[1].ValueKind != contract.Binary {
			t.Fatal(meta, err)
		}
		if _, err = importspec.DDL(engine, "target", "quoted\"table", cols); err != nil {
			t.Fatal(err)
		}
	}
}

func TestImportRejectsGeneratedFieldsAndPartialKeys(t *testing.T) {
	cols := []contract.StructureColumn{{Name: "id", Type: "INTEGER"}, {Name: "generated", Generated: true}}
	for _, engine := range []string{"postgresql", "kwdb", "sqlite"} {
		for _, request := range []contract.DataImportRequest{
			{Edits: []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"generated": {Text: "1"}}}}},
			{Mode: "update", MatchColumns: []string{"id"}, Edits: []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"id": {Null: true}}}}},
			{Mode: "delete"},
		} {
			if err := importspec.Validate(engine, cols, request); err == nil {
				t.Fatal("invalid import accepted", engine, request)
			}
		}
	}
}

func TestGridAppendOnlyImports(t *testing.T) {
	meta := []contract.StructureColumn{{Name: "id", Key: "PRI"}}
	req := contract.DataImportRequest{Edits: []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"id": {Text: "1"}}}}}
	for _, dialect := range []string{"db2", "access", "highgo", "yashandb"} {
		t.Run(dialect, func(t *testing.T) {
			if !importspec.AppendOnly(dialect) || importspec.Validate(dialect, meta, req) != nil {
				t.Fatal("append missing")
			}
			for _, bad := range []contract.DataImportRequest{{NewTable: true}, {Mode: "replace"}, {Mode: "update"}, {Mode: "delete"}, {ContinueOnError: true}, {Edits: make([]contract.DataEdit, 501)}} {
				if err := importspec.Validate(dialect, meta, bad); err == nil {
					t.Fatal("accepted unsupported import")
				}
			}
		})
	}
}
