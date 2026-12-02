package influxdb3

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type tableExportReceipt struct {
	Object                            contract.ObjectRef
	Fields                            []string
	Scope                             string
	Metadata, Query, VerifiedMetadata Receipt
	Observation                       uint64
	RowsEmitted                       int
	Reason                            string
}

// Full exports read one complete native query response; oversized responses
// fail explicitly. Selections retain their original complete page observation.
func (l *dataLease) exportStream(ctx context.Context, request contract.DataExportRequest, sink func(contract.DataExportRecord) error) (err error) {
	if ctx == nil || sink == nil || request.Object != l.object || request.Options.Object != l.object {
		return ErrInvalid
	}
	if request.SQL || request.Options.Offset != 0 || request.Options.Limit != 0 {
		return contract.ErrUnsupported
	}
	if e := validateDataReadOptions(request.Options); e != nil {
		return e
	}
	if request.Rows != nil && (len(request.Rows) == 0 || len(request.Rows) > contract.DataMaxPageSize) {
		return ErrInvalid
	}
	request = request.Clone()
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return e
	}
	defer done()
	l.mu.Lock()
	lost := l.pageLost
	l.mu.Unlock()
	if lost {
		return ErrRetired
	}
	native := tableExportReceipt{Object: l.object, Fields: slices.Clone(request.Fields), Scope: "table_response"}
	defer func() {
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			return
		}
		if errors.Is(err, ErrRetired) {
			l.mu.Lock()
			l.pageLost = true
			l.mu.Unlock()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			native.Reason = "cancelled"
		} else if errors.Is(err, contract.ErrDataConflict) {
			native.Reason = "source_changed"
		} else if native.Reason == "" {
			native.Reason = "read_failed"
		}
		raw, marshalErr := json.Marshal(native)
		if marshalErr != nil {
			err = errors.Join(err, marshalErr)
			return
		}
		err = &contract.DataExportError{Object: l.object, Reason: native.Reason, NativeJSON: string(raw), Err: err}
	}()
	var columns []contract.StructureColumn
	var rows [][]contract.Cell
	if request.Rows != nil {
		native.Scope = "original_page_observation"
		columns, rows, native.Observation, native.Query, err = l.exportObservation(request.Rows)
		if err != nil {
			return err
		}
	} else {
		client, e := l.s.open(ctx)
		if e != nil {
			return e
		}
		defer client.Close()
		var nativeColumns []Column
		nativeColumns, native.Metadata, err = client.Columns(ctx, l.object.Catalog, l.object.Name)
		if err != nil {
			return err
		}
		if len(nativeColumns) == 0 || len(nativeColumns) > 256 {
			return ErrBounds
		}
		columns = tableColumns(nativeColumns)
		var result []Row
		query := "SELECT * FROM " + quoteIdentifier(l.object.Schema) + "." + quoteIdentifier(l.object.Name) + " ORDER BY " + quoteIdentifier("time") + " DESC"
		result, native.Query, err = client.Query(ctx, l.object.Catalog, query)
		if err != nil {
			return err
		}
		var verified []Column
		verified, native.VerifiedMetadata, err = client.Columns(ctx, l.object.Catalog, l.object.Name)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(nativeColumns, verified) {
			native.Reason = "schema_changed"
			return contract.ErrDataExportChanged
		}
		if len(result)*len(columns) > 1<<20 {
			return ErrBounds
		}
		// Query-editor limits do not truncate a complete table export. Projection
		// batches remain bounded and every original value is checked before emission.
		for start := 0; start < len(result); start += 1000 {
			if err = ctx.Err(); err != nil {
				return err
			}
			batch, e := tableRows(result[start:min(start+1000, len(result))], columns)
			if e != nil {
				return e
			}
			rows = append(rows, batch...)
		}

	}
	fields := request.Fields
	if len(fields) == 0 {
		for _, column := range columns {
			fields = append(fields, column.Name)
		}
	}
	native.Fields = slices.Clone(fields)
	indices := make([]int, len(fields))
	seen := make(map[string]bool, len(fields))
	for i, field := range fields {
		indices[i] = slices.IndexFunc(columns, func(c contract.StructureColumn) bool { return c.Name == field })
		if indices[i] < 0 || seen[field] {
			native.Reason = "schema_changed"
			return contract.ErrDataExportChanged
		}
		seen[field] = true
	}
	for _, row := range rows {
		if err = ctx.Err(); err != nil {
			return err
		}
		values := make([]contract.DataValue, len(indices))
		for i, index := range indices {
			cell := row[index]
			values[i] = contract.DataValue{Kind: cell.Kind, Text: cell.Text, Null: cell.Kind == contract.Null}
		}
		if err = sink(contract.DataExportRecord{Values: values}); err != nil {
			native.Reason = "sink_failed"
			return err
		}
		native.RowsEmitted++
	}
	if request.Rows != nil {
		l.mu.Lock()
		changed := l.observation != native.Observation
		l.mu.Unlock()
		if changed {
			return contract.ErrDataConflict
		}
	}
	return ctx.Err()
}

func (l *dataLease) exportObservation(snapshots []*contract.RowSnapshot) ([]contract.StructureColumn, [][]contract.Cell, uint64, Receipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil, nil, 0, Receipt{}, contract.ErrRevoked
	}
	rows := make([][]contract.Cell, len(snapshots))
	for i, snapshot := range snapshots {
		if snapshot == nil {
			return nil, nil, 0, Receipt{}, ErrInvalid
		}
		index, err := l.rowIndexLocked(snapshot.Ref)
		if err != nil {
			return nil, nil, 0, Receipt{}, err
		}
		if !reflect.DeepEqual(snapshot, l.snapshotLocked(index, snapshot.Ref.Database, true)) {
			return nil, nil, 0, Receipt{}, contract.ErrDataConflict
		}
		rows[i] = slices.Clone(l.rows[index])
	}
	return slices.Clone(l.columns), rows, l.observation, l.pageReceipt.Clone(), nil
}

func (l *dataLease) exportRows(ctx context.Context, id int64, db, name string, options contract.DataOptions, fields []string, sink func([]contract.DataValue) error) error {
	if err := l.identity(id, db, name); err != nil {
		return err
	}
	if sink == nil {
		return ErrInvalid
	}
	return l.exportStream(ctx, contract.DataExportRequest{Object: l.object, Options: options, Fields: fields}, func(record contract.DataExportRecord) error { return sink(record.Values) })
}
