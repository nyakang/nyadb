package db2

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type db2ImportSource struct {
	rows   []contract.DataEdit
	closed bool
}

func (s *db2ImportSource) Next(context.Context) (contract.DataEdit, error) {
	if len(s.rows) == 0 {
		return contract.DataEdit{}, io.EOF
	}
	row := s.rows[0]
	s.rows = s.rows[1:]
	return row, nil
}
func (s *db2ImportSource) Close() error { s.closed = true; return nil }

func verifyDB2Import(t *testing.T, ctx context.Context, s *Session, schema string, q contract.QueryLease) {
	t.Helper()
	data := contract.ComposeData(s)
	if !data.Capabilities.Import || data.Importer == nil || data.StreamImporter == nil || data.ImportDialect != "db2" {
		t.Fatal("no Db2 import binding")
	}
	row := func(id, label string) contract.DataEdit {
		return contract.DataEdit{Kind: "insert", Values: map[string]contract.DataValue{"ID": {Text: id}, "LABEL": {Text: label}, "PRICE": {Text: "10.75"}}}
	}
	check := func(expected string) {
		t.Helper()
		r, err := q.Execute(ctx, "", "SELECT COUNT(*) FROM ITEMS")
		if err != nil || r.Sets[0].Rows[0][0].Text != expected {
			t.Fatal("row count", err)
		}
	}
	run := func(r contract.DataImportRequest) (*contract.DataImportResult, error) {
		return data.Importer(ctx, s.id, schema, "ITEMS", r)
	}
	for _, bad := range []contract.DataImportRequest{
		{Mode: "replace", Edits: []contract.DataEdit{row("2", "no")}},
		{ContinueOnError: true, Edits: []contract.DataEdit{row("2", "no")}},
		{NewTable: true, Edits: []contract.DataEdit{row("2", "no")}},
		{Edits: []contract.DataEdit{{Kind: "delete"}}},
		{Edits: make([]contract.DataEdit, 501)},
		{Edits: []contract.DataEdit{row("2147483648", "overflow")}},
	} {
		if _, err := run(bad); err == nil {
			t.Fatal("unsafe import accepted")
		}
	}
	batch, err := run(contract.DataImportRequest{Edits: []contract.DataEdit{row("2", "rolled back"), row("1", "duplicate"), row("3", "not submitted")}})
	if err == nil || batch == nil || batch.Committed || batch.CommitUncertain || len(batch.Receipts) != 1 || contract.ValidateDataImportBatchReceipt(batch.Receipts[0]) != nil || batch.Rows[0].Status != "rolled_back" || batch.Rows[1].Status != "failed" || batch.Rows[2].Status != "not_processed" || !strings.Contains(batch.Rows[1].Error, "23505") {
		t.Fatal("rollback receipt", batch, err)
	}
	check("1")
	var source *db2ImportSource
	req := contract.DataImportStreamRequest{Rows: 3, Generation: s.Generation(), Open: func(context.Context) (contract.DataImportRowSource, error) {
		source = &db2ImportSource{rows: []contract.DataEdit{row("2", "O'Reilly 中文"), row("3", "ok")}}
		return source, nil
	}}
	stream := func() (*contract.DataImportStreamResult, error) {
		return data.StreamImporter(ctx, s.id, schema, "ITEMS", req)
	}
	if _, err = stream(); err == nil || !source.closed {
		t.Fatal("short read", err)
	}
	req.Rows = 1
	if _, err = stream(); err == nil || !source.closed {
		t.Fatal("extra row", err)
	}
	req.Rows = 2
	req.Generation++
	if _, err = stream(); !errors.Is(err, contract.ErrRevoked) {
		t.Fatal("generation", err)
	}
	req.Generation--
	check("1")
	journal := errors.New("journal unavailable")
	req.RecordReceipt = func(r contract.DataImportBatchReceipt) error {
		if !source.closed || r.Object != s.Namespace(schema).Object("table", "ITEMS") || r.State != "committed" || r.CommittedRows != 2 || !strings.Contains(r.NativeJSON, "Commit") || contract.ValidateDataImportBatchReceipt(r) != nil {
			t.Fatal("commit receipt")
		}
		r.Rows[0].Status = "changed"
		return journal
	}
	out, err := stream()
	if !errors.Is(err, journal) || out == nil || !out.Committed || out.CommitUncertain || out.CommittedRows != 2 || out.LastReceipt.Rows[0].Status != "committed" {
		t.Fatal("lost commit on journal failure", err)
	}
	check("3")
	r, err := q.Execute(ctx, "", "SELECT LABEL,PRICE FROM ITEMS WHERE ID=2")
	if err != nil || r.Sets[0].Rows[0][0].Text != "O'Reilly 中文" || r.Sets[0].Rows[0][1].Text != "10.75" {
		t.Fatal("readback", err)
	}
	if _, err = q.Execute(ctx, "", "DELETE FROM ITEMS WHERE ID IN (2,3)"); err != nil {
		t.Fatal(err)
	}
	req.RecordReceipt = nil
	req.Rows = 500
	req.Open = func(context.Context) (contract.DataImportRowSource, error) {
		source = &db2ImportSource{}
		for i := range 500 {
			source.rows = append(source.rows, row(strconv.Itoa(i+2), "boundary"))
		}
		return source, nil
	}
	out, err = stream()
	if err != nil || out == nil || !out.Committed || out.CommittedRows != 500 || len(out.Rows) != 100 || out.LastReceipt == nil || len(out.LastReceipt.Rows) != 500 || contract.ValidateDataImportBatchReceipt(*out.LastReceipt) != nil {
		t.Fatal("full transaction lost rows or receipts", err)
	}
	check("501")
	if _, err = q.Execute(ctx, "", "DELETE FROM ITEMS WHERE ID BETWEEN 2 AND 501"); err != nil {
		t.Fatal(err)
	}
	check("1")
}
