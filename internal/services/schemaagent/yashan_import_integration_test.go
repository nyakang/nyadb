package schemaagent

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func verifyYashanImport(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	imports := s.DataImports()
	if imports.Dialect != "yashandb" || imports.Importer == nil || imports.StreamImporter == nil {
		t.Fatal("YashanDB import binding missing")
	}
	name := fmt.Sprintf("NYA_IMPORT_%d", time.Now().UnixNano())
	run := func(sql string) {
		t.Helper()
		if _, err := q.Execute(ctx, n.Schema, sql); err != nil {
			t.Fatal(sql, err)
		}
	}
	run("CREATE TABLE " + n.Schema + "." + name + " (ID INTEGER PRIMARY KEY, LABEL VARCHAR(120))")
	defer run("DROP TABLE " + n.Schema + "." + name)
	row := func(id, label string) contract.DataEdit {
		return contract.DataEdit{Kind: "insert", Values: map[string]contract.DataValue{"ID": {Text: id}, "LABEL": {Text: label}}}
	}
	result, err := imports.Importer(ctx, s.id, n.Schema, name, contract.DataImportRequest{Edits: []contract.DataEdit{row("1", "中文")}})
	if err != nil || result == nil || !result.Committed || result.CommittedRows != 1 || len(result.Receipts) != 1 || contract.ValidateDataImportBatchReceipt(result.Receipts[0]) != nil {
		t.Fatal("YashanDB import commit", result, err)
	}
	failed, err := imports.Importer(ctx, s.id, n.Schema, name, contract.DataImportRequest{Edits: []contract.DataEdit{row("2", "rolled back"), row("1", "duplicate"), row("3", "not processed")}})
	if err == nil || failed == nil || failed.Committed || failed.CommitUncertain || len(failed.Receipts) != 1 || contract.ValidateDataImportBatchReceipt(failed.Receipts[0]) != nil || len(failed.Rows) != 3 || failed.Rows[0].Status != "rolled_back" || failed.Rows[1].Status != "failed" || failed.Rows[2].Status != "not_processed" || !strings.Contains(failed.Rows[1].Error, "SQLSTATE 23000 vendor 2030") {
		t.Fatal("YashanDB import rollback", failed, err)
	}
	if _, err = imports.Importer(ctx, s.id, n.Schema, name, contract.DataImportRequest{Edits: []contract.DataEdit{row("4", "")}}); err == nil {
		t.Fatal("empty text silently converted to NULL")
	}
	check, err := q.Execute(ctx, n.Schema, "SELECT LABEL FROM "+n.Schema+"."+name)
	if err != nil || len(check.Sets) != 1 || len(check.Sets[0].Rows) != 1 || check.Sets[0].Rows[0][0].Text != "中文" {
		t.Fatal("YashanDB partial commit", check, err)
	}
}
