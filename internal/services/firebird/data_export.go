package firebird

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"math"
	"slices"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// Retain only the last bounded page, not an accumulating copy of the export.
// Original responses are evidence; subsequent reads never repair this receipt.
type exportReceipt struct {
	Object                      contract.ObjectRef
	Options                     contract.DataOptions
	Rows                        []*contract.RowSnapshot
	SQL                         bool
	Fields                      []string
	Structure                   *contract.TableStructure
	Query, Phase, Reason, Error string
	Opened                      []writeReceipt
	LastPage, Finished, Closed  *writeReceipt
	Pages, RowsEmitted          int64
	Complete                    bool
}

func (s *Session) DataExports() contract.DataExports {
	if !s.Capabilities().Export {
		return contract.DataExports{}
	}
	// SQL is generated from native metadata in the original export snapshot.
	return contract.DataExports{Formats: []string{"csv", "tsv", "json", "sql"}, Stream: s.exportStream, Exporter: s.export, JSONL: s.jsonl}
}

func (s *Session) export(ctx context.Context, id int64, database, name string, o contract.DataOptions, fields []string, sink func([]contract.DataValue) error) error {
	if id != s.profileID || database != s.config.Database || sink == nil {
		return connections.ErrInvalid
	}
	ref := o.Object
	if ref == (contract.ObjectRef{}) {
		ref = s.Namespace(database).Object("", name)
	}
	if ref.Name != name {
		return connections.ErrInvalid
	}
	return s.exportStream(ctx, contract.DataExportRequest{Object: ref, Options: o, Fields: fields}, func(r contract.DataExportRecord) error { return sink(r.Values) })
}

func (s *Session) exportStream(ctx context.Context, request contract.DataExportRequest, sink func(contract.DataExportRecord) error) (err error) {
	id, database, name := request.Object.ProfileID, request.Object.Catalog, request.Object.Name
	o, fields := request.Options, request.Fields
	if ctx == nil || sink == nil || id != s.profileID || database != s.config.Database || request.Object.Namespace() != s.Namespace(database) {
		return connections.ErrInvalid
	}
	if !s.Capabilities().Export || o.Offset != 0 || o.Limit != 0 || o.UseKeyset || o.After != nil {
		return contract.ErrUnsupported
	}
	if o.Object != (contract.ObjectRef{}) && o.Object != request.Object {
		return connections.ErrInvalid
	}
	if request.Rows != nil && (len(request.Rows) == 0 || len(request.Rows) > contract.DataMaxPageSize) {
		return connections.ErrInvalid
	}
	if request.Rows != nil && (o.Condition != nil || len(o.Filters) > 0 || o.FilterMode != "" || o.FilterColumn != "" || o.FilterValue != "" || len(o.Sorts) > 0 || o.SortColumn != "" || o.SortDescending) {
		return connections.ErrInvalid
	}
	if _, err = contract.EffectiveDataExpression(o); err != nil {
		return err
	}
	request = request.Clone()
	o, fields = request.Options, request.Fields
	o.Object = request.Object
	native := exportReceipt{Object: request.Object, Options: o, Fields: fields, Rows: request.Rows, SQL: request.SQL, Phase: "open"}
	defer func() {
		if err == nil {
			return
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			native.Reason = "cancelled"
		} else if native.Reason == "" {
			native.Reason = "read_failed"
		}
		native.Error = err.Error()
		raw, e := json.Marshal(native)
		if e != nil {
			err = errors.Join(err, e)
			return
		}
		err = &contract.DataExportError{Object: native.Object, Reason: native.Reason, NativeJSON: string(raw), Err: err}
	}()
	original, opened, err := s.process.openSession(ctx, false, true)
	for _, r := range opened {
		native.Opened = append(native.Opened, originalReceipt(r))
		s.observed("export-open", r)
	}
	if err != nil {
		return err
	}
	defer func() {
		r, e := original.Close()
		receipt := originalReceipt(r)
		native.Closed = &receipt
		s.observed("export-close", r)
		err = errors.Join(err, managedFailure(e), ctx.Err())
	}()
	native.Phase = "metadata"
	ref := o.Object
	if ref.Kind == "" {
		ref = contract.ObjectRef{}
	}
	t, err := s.resolveData(ctx, original, id, database, name, ref)
	if err != nil {
		return err
	}
	native.Object, native.Structure = t.Object, t
	if request.SQL && t.Object.Kind != "table" {
		return contract.ErrUnsupported
	}
	columns := slices.Clone(t.Columns)
	if len(fields) > 0 {
		columns = nil
		seen := map[string]bool{}
		for _, name := range fields {
			i := slices.IndexFunc(t.Columns, func(c contract.StructureColumn) bool { return c.Name == name })
			if i < 0 || seen[name] {
				return connections.ErrInvalid
			}
			seen[name] = true
			columns = append(columns, t.Columns[i])
		}
	}
	projection := &contract.TableStructure{Columns: columns}
	selectSQL, err := dataBoundedProjection(projection, contract.DataExportFieldMaxBytes, contract.DataExportRowMaxBytes)
	if err != nil {
		return err
	}
	tail, err := dataWhereOrder(t, o, false)
	if err != nil {
		return err
	}
	base := "SELECT " + selectSQL + " FROM " + quotedName(name)
	if request.Rows == nil {
		native.Query = base + tail
		if err = s.exportCursor(ctx, original, projection, &native, 0, sink); err != nil {
			return err
		}
	} else {
		allowToken, e := s.readTokenAvailable(ctx, original, t)
		if e != nil {
			return e
		}
		for _, row := range request.Rows {
			where, e := s.exportOriginalWhere(t, row, allowToken)
			if e != nil {
				native.Reason = "source_changed"
				return e
			}
			native.Query = base + " WHERE " + where + " ROWS 1 TO 2"
			if err = s.exportCursor(ctx, original, projection, &native, 1, sink); err != nil {
				return err
			}
		}
	}

	// A final row reaching the sink is insufficient. Confirm the original
	// server transaction ended, including failures after the final batch.
	native.Phase = "finish"
	r, e := original.Call(ctx, "rollback_manual_transaction", map[string]any{})
	receipt := originalReceipt(r)
	native.Finished = &receipt
	s.observed("export-finish", r)
	if !controlAcknowledged(r) {
		return errors.Join(contract.ErrDataExportIncomplete, e)
	}
	return ctx.Err()
}

func (s *Session) exportCursor(ctx context.Context, original *ManagedSession, projection *contract.TableStructure, native *exportReceipt, expected int, sink func(contract.DataExportRecord) error) (err error) {
	// One original result set in one read-only repeatable-read attachment.
	// The Java reader prefetches at most one additional bounded row.
	native.Phase = "cursor"
	columns := projection.Columns
	before := native.RowsEmitted
	cursor, page, err := original.original.OpenQueryCursor(ctx, agentbridge.QueryCursorOptions{SQL: native.Query, PageSize: 1, MaxRows: math.MaxInt32, TimeoutSeconds: s.config.QueryTimeoutSeconds, Decoder: DecodeValue})
	observe := func() {
		r := originalReceipt(page.Receipt)
		native.LastPage = &r
		s.observed("export-page", page.Receipt)
	}
	observe()
	if err != nil {
		return managedFailure(err)
	}
	defer func() { err = errors.Join(err, managedFailure(cursor.Close())) }()
	for {
		if err = ctx.Err(); err != nil {
			return err
		}
		if page.SQL.Truncated || len(page.SQL.Sets) != 1 {
			native.Reason = "incomplete"
			return contract.ErrDataExportIncomplete
		}
		native.Pages++
		for _, raw := range page.SQL.Sets[0].Rows {
			if expected > 0 && native.RowsEmitted-before >= int64(expected) {
				native.Reason = "source_changed"
				return contract.ErrDataConflict
			}
			native.Phase = "values"
			n := len(columns)
			if len(raw) != n*3+1 {
				return contract.ErrDataPage
			}
			size, e := dataLength(raw[n*3])
			if e != nil {
				return e
			}
			if size > contract.DataExportRowMaxBytes {
				native.Reason = "incomplete"
				return contract.ErrDataEditLimit
			}
			cells, _, _, e := dataRows(projection, raw[:n*3], contract.DataExportFieldMaxBytes, true)
			if e != nil {
				native.Reason = "incomplete"
				return e
			}
			values := make([]contract.DataValue, n)
			for i, cell := range cells {
				if cell.Kind != contract.Null {
					digest := sha256.Sum256(raw[i].Bytes)
					if !bytes.Equal(digest[:], raw[n+i].Bytes) {
						return contract.ErrDataExportIncomplete
					}
				}
				values[i] = contract.DataValue{Kind: cell.Kind, Text: cell.Text, Bytes: cell.Bytes, Null: cell.Kind == contract.Null, Binary: cell.Kind == contract.Binary}
			}
			native.Phase = "sink"
			record := contract.DataExportRecord{Values: values}
			if native.SQL {
				record.SQL, e = exportInsert(native.Object, columns, values)
				if e != nil {
					if errors.Is(e, contract.ErrDataExportIncomplete) {
						native.Reason = "incomplete"
					}
					return e
				}
			}
			if e = sink(record); e != nil {
				native.Reason = "sink_failed"
				return e
			}
			native.RowsEmitted++
		}
		if !page.HasMore {
			break
		}
		native.Phase = "fetch"
		page, err = cursor.Fetch(ctx, 1)
		observe()
		if err != nil {
			return managedFailure(err)
		}
	}
	if expected > 0 && native.RowsEmitted-before != int64(expected) {
		native.Reason = "source_changed"
		return contract.ErrDataConflict
	}
	return nil
}

func (s *Session) jsonl(ctx context.Context, object contract.ObjectRef, writer io.Writer) error {
	if writer == nil {
		return connections.ErrInvalid
	}
	encoder := json.NewEncoder(writer)
	return s.export(ctx, object.ProfileID, object.Catalog, object.Name, contract.DataOptions{Object: object}, nil, func(values []contract.DataValue) error { return encoder.Encode(values) })
}

var _ contract.DataExportsProvider = (*Session)(nil)
