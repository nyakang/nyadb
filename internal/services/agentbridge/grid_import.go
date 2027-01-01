package agentbridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/importspec"
)

// GridImports binds append-only file imports to the adapter's isolated
// ExecuteGridTransaction saver. Providers with other native receipts must
// supply their own projection instead.
func GridImports(dialect string, generation uint64, namespace func(string) contract.NamespaceRef, edits contract.DataEdits) contract.DataImports {
	if !importspec.GridAppend(dialect) || edits.Saver == nil || !edits.NativeReceipts || generation == 0 || namespace == nil {
		return contract.DataImports{}
	}
	s := gridImporter{generation: generation, namespace: namespace, edits: edits}
	return contract.DataImports{Dialect: dialect, Importer: s.importRows, StreamImporter: s.importStream}
}

type gridImporter struct {
	generation uint64
	namespace  func(string) contract.NamespaceRef
	edits      contract.DataEdits
}

func validateAppend(r contract.DataImportRequest) error {
	if r.NewTable || r.ContinueOnError || len(r.MatchColumns) != 0 || len(r.Columns) != 0 || r.Mode != "" && r.Mode != "append" {
		return contract.ErrUnsupported
	}
	return nil
}

func (s gridImporter) importRows(ctx context.Context, id int64, schema, name string, r contract.DataImportRequest) (*contract.DataImportResult, error) {
	if err := validateAppend(r); err != nil {
		return nil, err
	}
	if len(r.Edits) == 0 || len(r.Edits) > importspec.GridMaxRows {
		return nil, contract.ErrDataEditLimit
	}
	for _, e := range r.Edits {
		if e.GraphEndpoints != nil {
			return nil, contract.ErrUnsupported
		}
	}
	owned, err := importspec.Own(r)
	if err != nil {
		return nil, err
	}
	saved, err := s.edits.Saver(ctx, id, schema, name, owned.Edits)
	if saved == nil || saved.NativeJSON == "" {
		return nil, err
	}
	result := &contract.DataImportResult{Saved: saved, Committed: saved.CommitConfirmed, CommitUncertain: saved.CommitUncertain}
	receipt := contract.DataImportBatchReceipt{Object: s.namespace(schema).Object("table", name), Generation: s.generation, Sequence: 1, FirstRow: 1, LastRow: int64(len(r.Edits)), NativeJSON: saved.NativeJSON}
	// Keep the transaction acknowledgement intact. On a failed statement
	// later rows were never submitted, even when the rollback succeeded.
	var tx transactionReceipt
	if json.Unmarshal([]byte(saved.NativeJSON), &tx) != nil {
		return nil, ErrProtocol
	}
	switch {
	case saved.CommitConfirmed:
		receipt.State = "committed"
		receipt.Changed = true
		receipt.CommittedRows = int64(saved.Applied)
		result.Changed = true
		result.CommittedRows = receipt.CommittedRows
	case saved.CommitUncertain:
		receipt.State = "uncertain"
	case len(tx.Statements) != 0:
		receipt.State = "rolled_back"
	default:
		receipt.State = "not_executed"
	}
	for i := range r.Edits {
		row := contract.DataImportRowResult{Database: schema, Table: name, Kind: "insert", Row: i + 1, Status: receipt.State}
		if !saved.CommitConfirmed && !saved.CommitUncertain {
			if i >= len(tx.Statements) || !tx.Statements[i].Dispatched {
				row.Status = "not_processed"
			} else if tx.Statements[i].RemoteError != nil {
				row.Status = "failed"
				row.Error = tx.Statements[i].RemoteError.Error()
			}
		}
		result.Rows = append(result.Rows, row)
	}
	receipt.Rows = contract.CloneDataImportRows(result.Rows)
	result.Receipts = []contract.DataImportBatchReceipt{receipt}
	return result, err
}

// Buffer a single bounded transaction. Verify count, EOF and source close
// before any DML. A later journal error must not erase a confirmed commit.
func (s gridImporter) importStream(ctx context.Context, id int64, schema, name string, r contract.DataImportStreamRequest) (*contract.DataImportStreamResult, error) {
	if r.Generation != 0 && r.Generation != s.generation {
		return nil, contract.ErrRevoked
	}
	if err := validateAppend(r.Request); err != nil {
		return nil, err
	}
	if r.Open == nil || r.IgnoreForeignKeys || r.ExtendedInsert || r.CanonicalBackupValues || len(r.Request.Edits) != 0 {
		return nil, contract.ErrUnsupported
	}
	if r.Rows <= 0 || r.Rows > importspec.GridMaxRows {
		return nil, contract.ErrDataEditLimit
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	source, err := r.Open(ctx)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return nil, contract.ErrDataPage
	}
	edits, readErr := readAppendRows(ctx, source, r.Rows)
	if err = errors.Join(readErr, source.Close(), ctx.Err()); err != nil {
		return nil, err
	}
	r.Request.Edits = edits
	batch, err := s.importRows(ctx, id, schema, name, r.Request)
	if batch == nil {
		return nil, err
	}
	receipt := batch.Receipts[0]
	out := &contract.DataImportStreamResult{Committed: batch.Committed, CommitUncertain: batch.CommitUncertain, Incremental: true, Changed: batch.Changed, CommittedRows: batch.CommittedRows, LastReceipt: &receipt, Rows: contract.CloneDataImportRows(batch.Rows[:min(len(batch.Rows), 100)])}
	if r.RecordReceipt != nil {
		e := r.RecordReceipt(contract.CloneDataImportBatchReceipt(receipt))
		if e == nil {
			out.ReceiptsRecorded = 1
		}
		err = errors.Join(err, e)
	}
	for _, row := range batch.Rows {
		if r.Record != nil {
			if e := r.Record(row); e != nil {
				return out, errors.Join(err, e)
			}
		}
		out.Progress.Processed++
		switch row.Status {
		case "committed", "uncertain", "rolled_back":
			out.Progress.Prepared++
		case "failed":
			out.Progress.Failed++
		}
		if r.Progress != nil {
			r.Progress(out.Progress)
		}
	}
	return out, err
}

func readAppendRows(ctx context.Context, source contract.DataImportRowSource, rows int64) ([]contract.DataEdit, error) {
	var edits []contract.DataEdit
	budget := contract.MaxDataImportBytes
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		edit, err := source.Next(ctx)
		if err == io.EOF {
			if int64(len(edits)) != rows {
				return nil, contract.ErrDataPage
			}
			return edits, nil
		}
		if err != nil {
			return nil, err
		}
		if int64(len(edits)) >= rows || edit.GraphEndpoints != nil {
			return nil, contract.ErrDataPage
		}
		for k, v := range edit.Values {
			budget -= len(k) + len(v.Bytes) + len(v.Text)
			if budget < 0 {
				return nil, contract.ErrDataEditLimit
			}
		}
		owned, err := importspec.Own(contract.DataImportRequest{Edits: []contract.DataEdit{edit}})
		if err != nil {
			return nil, err
		}
		edits = append(edits, owned.Edits[0])
	}
}
