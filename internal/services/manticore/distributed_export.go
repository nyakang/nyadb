package manticore

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"slices"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// Keep the original request, last batch and topology observations rather than
// accumulating every exported row or rewriting a failure after a later read.
type distributedExportReceipt struct {
	Object                        contract.ObjectRef
	Options                       contract.DataOptions
	Fields                        []string
	Topology, LastTopology        *contract.TableStructure
	Probe, LastProbe              json.RawMessage
	Phase, Reason, Error, Warning string
	Complete                      bool
	RowsEmitted                   int64
	CompletedBatches              int64
	Batch                         struct {
		Offset       int64
		Limit        int
		Query        string
		NativeJSON   json.RawMessage
		Columns      []contract.Column
		ReturnedRows int
	}
}

func (d *dataLease) distributedExport(ctx context.Context, m *contract.TableStructure, o contract.DataOptions, fields []string, sink func([]contract.StructureColumn, []contract.Cell) error) (err error) {
	receipt := distributedExportReceipt{Object: d.object, Options: o, Fields: slices.Clone(fields), Topology: m, Phase: "reserve"}
	defer func() {
		if err == nil {
			return
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			receipt.Reason = "cancelled"
		} else if receipt.Reason == "" {
			receipt.Reason = "read_failed"
		}
		receipt.Error = err.Error()
		raw, marshalErr := json.Marshal(receipt)
		if marshalErr != nil {
			err = errors.Join(err, marshalErr)
			return
		}
		err = &contract.DataExportError{Object: d.object, Reason: receipt.Reason, NativeJSON: string(raw), Err: err}
	}()
	owner, err := d.auxiliary()
	if err != nil {
		return err
	}
	defer owner.Release()
	receipt.Phase = "probe"
	shape, probe, err := d.distributedShape(ctx, owner, m)
	receipt.Probe = json.RawMessage(probe.NativeJSON)
	if err != nil {
		return err
	}
	if warning := resultWarnings(probe); warning != "" {
		receipt.Reason, receipt.Warning = "incomplete", warning
		return contract.ErrDataExportIncomplete
	}
	checkTopology := func() error {
		after, e := d.table(ctx)
		receipt.LastTopology = after
		if e != nil {
			return e
		}
		if metadataSignature(m) != metadataSignature(after) {
			receipt.Reason = "source_changed"
			return contract.ErrDataExportChanged
		}
		return nil
	}
	var original []contract.StructureColumn
	for offset := int64(0); ; offset += exportBatch {
		if offset > math.MaxInt32-exportBatch {
			return contract.ErrUnsupported
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		receipt.Phase = "topology_before"
		if err = checkTopology(); err != nil {
			return err
		}
		q, e := selectData(shape, o, nil, offset, exportBatch)
		if e != nil {
			return e
		}
		receipt.Phase = "query"
		receipt.Batch.Offset, receipt.Batch.Limit, receipt.Batch.Query = offset, exportBatch, q.sql
		receipt.Batch.Columns, receipt.Batch.NativeJSON, receipt.Batch.ReturnedRows = nil, nil, 0
		r, e := owner.Execute(ctx, d.object.Catalog, q.sql)
		receipt.Batch.NativeJSON = json.RawMessage(r.NativeJSON)
		if len(r.Sets) == 1 {
			receipt.Batch.Columns = slices.Clone(r.Sets[0].Columns)
			receipt.Batch.ReturnedRows = len(r.Sets[0].Rows)
		}
		if e != nil {
			return e
		}
		if warning := resultWarnings(r); warning != "" {
			receipt.Reason, receipt.Warning = "incomplete", warning
			return contract.ErrDataExportIncomplete
		}
		if len(r.Sets) != 1 || r.Truncated || len(r.Sets[0].Truncation) != 0 || len(r.Sets[0].Rows) > exportBatch {
			receipt.Reason = "incomplete"
			return contract.ErrDataExportIncomplete
		}
		set := r.Sets[0]
		columns, e := distributedColumns(set.Columns)
		if e != nil {
			return e
		}
		if original == nil {
			original = columns
		} else if !reflect.DeepEqual(original, columns) {
			receipt.Reason = "schema_changed"
			return contract.ErrDataExportChanged
		}
		projection := make([]int, 0, len(columns))
		selected := make([]contract.StructureColumn, 0, len(columns))
		seen := map[string]bool{}
		if len(fields) == 0 {
			for i, c := range columns {
				projection = append(projection, i)
				selected = append(selected, c)
			}
		} else {
			for _, name := range fields {
				if seen[name] {
					return contract.ErrDataPage
				}
				seen[name] = true
				index := slices.IndexFunc(columns, func(c contract.StructureColumn) bool { return c.Name == name })
				if index < 0 {
					receipt.Reason = "schema_changed"
					return contract.ErrDataExportChanged
				}
				projection = append(projection, index)
				selected = append(selected, columns[index])
			}
		}
		receipt.Phase = "rows"
		for _, row := range set.Rows {
			if e = ctx.Err(); e != nil {
				return e
			}
			cells, e := dataCells(columns, set.Columns, row, false)
			if e != nil {
				return e
			}
			values := make([]contract.Cell, len(projection))
			for i, index := range projection {
				values[i] = cells[index]
			}
			if e = sink(slices.Clone(selected), values); e != nil {
				receipt.Reason = "sink_failed"
				return e
			}
			receipt.RowsEmitted++
		}
		// Also sample after the final batch and its sink acknowledgements. A
		// definition changed while reading/emitting must not complete an export.
		// These observations do not lock topology or create a consistent snapshot.
		receipt.Phase = "topology_after"
		if err = checkTopology(); err != nil {
			return err
		}
		receipt.Phase = "shape_after"
		afterShape, afterProbe, e := d.distributedShape(ctx, owner, m)
		receipt.LastProbe = json.RawMessage(afterProbe.NativeJSON)
		if e != nil {
			return e
		}
		if warning := resultWarnings(afterProbe); warning != "" {
			receipt.Reason, receipt.Warning = "incomplete", warning
			return contract.ErrDataExportIncomplete
		}
		if !reflect.DeepEqual(shape.Columns, afterShape.Columns) {
			receipt.Reason = "schema_changed"
			return contract.ErrDataExportChanged
		}
		receipt.CompletedBatches++
		if len(set.Rows) < exportBatch {
			return nil
		}
	}
}
