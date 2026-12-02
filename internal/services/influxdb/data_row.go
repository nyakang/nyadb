package influxdb

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"reflect"
	"slices"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type tableObservation struct {
	Object      contract.ObjectRef
	Observation uint64
	Row         int
	Signature   string
}

func (l *dataLease) snapshotLocked(index int, db string, preview bool) *contract.RowSnapshot {
	identity := tableObservation{Object: l.object, Observation: l.observation, Row: index}
	identity.Signature = l.sign(identity)
	raw, _ := json.Marshal(identity)
	s := &contract.RowSnapshot{Mode: "values", ReadToken: identity.Signature, Metadata: identity.Signature, Ref: contract.RowRef{Object: l.object, Database: db, Table: l.object.Name, Columns: []string{"_nyadb_influx_observation"}, Values: [][]byte{raw}}}
	for i, c := range l.columns {
		s.Columns = append(s.Columns, c.Name)
		value := l.rows[index][i].Clone()
		if preview {
			runes := []rune(value.Text)
			if len(runes) > 1024 {
				value.Text = string(runes[:1024])
				value.Truncated = true
			}
		}
		s.Original = append(s.Original, value)
	}
	return s
}
func (l *dataLease) previewLocked(index int, row []contract.Cell, db string, budget *int) ([]contract.DataCell, *contract.RowSnapshot, error) {
	snapshot := l.snapshotLocked(index, db, true)
	out := make([]contract.DataCell, len(row))
	*budget -= len(snapshot.Ref.Values[0])*2 + 1024
	for i, cell := range snapshot.Original {
		value := cell.Clone()
		*budget -= len(value.Text)*2 + 256
		if *budget < 0 {
			return nil, nil, ErrBounds
		}
		out[i] = contract.DataCell{Value: &value, Text: value.Text, Null: value.Kind == contract.Null, Truncated: value.Truncated}
	}
	return out, snapshot, nil
}
func (l *dataLease) rowIndexLocked(ref contract.RowRef) (int, error) {
	var identity tableObservation
	if ref.Object != l.object || ref.Database != l.object.Catalog || ref.Table != l.object.Name || !slices.Equal(ref.Columns, []string{"_nyadb_influx_observation"}) || len(ref.Values) != 1 || len(ref.Values[0]) > 8192 || len(ref.TypedValues) != 0 || json.Unmarshal(ref.Values[0], &identity) != nil {
		return 0, ErrInvalid
	}
	signature := identity.Signature
	identity.Signature = ""
	if identity.Object != l.object || !hmac.Equal([]byte(signature), []byte(l.sign(identity))) {
		return 0, ErrInvalid
	}
	if identity.Observation != l.observation || identity.Row < 0 || identity.Row >= len(l.rows) {
		return 0, contract.ErrDataConflict
	}
	// No server key or table incarnation is inferred from this private response reference.
	expected := l.snapshotLocked(identity.Row, ref.Database, true).Ref
	if !reflect.DeepEqual(ref, expected) {
		return 0, ErrInvalid
	}
	return identity.Row, nil
}
func (l *dataLease) row(ctx context.Context, id int64, db, name string, ref contract.RowRef) (*contract.DataRow, error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	db = l.object.Catalog
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	l.mu.Lock()
	defer l.mu.Unlock()
	index, e := l.rowIndexLocked(ref)
	if e != nil {
		return nil, e
	}
	total := 0
	for _, v := range l.rows[index] {
		total += len(v.Text)
	}
	if total > 1<<20 {
		return nil, ErrBounds
	}
	out := &contract.DataRow{Columns: slices.Clone(l.columns), Snapshot: l.snapshotLocked(index, db, false), PreviewSnapshot: l.snapshotLocked(index, db, true), Values: map[string]contract.DataValue{}}
	for i, c := range l.columns {
		v := l.rows[index][i]
		out.Values[c.Name] = contract.DataValue{Kind: v.Kind, Text: v.Text, Null: v.Kind == contract.Null}
	}
	return out, ctx.Err()
}
func (l *dataLease) chunk(ctx context.Context, id int64, db, name, field string, ref contract.RowRef, offset int64, units int) (*contract.FieldChunk, error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	db = l.object.Catalog
	if offset < 0 || units < 1 || units > 1024 {
		return nil, ErrBounds
	}
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	l.mu.Lock()
	defer l.mu.Unlock()
	index, e := l.rowIndexLocked(ref)
	if e != nil {
		return nil, e
	}
	column := slices.IndexFunc(l.columns, func(c contract.StructureColumn) bool { return c.Name == field })
	if column < 0 {
		return nil, contract.ErrUnsupported
	}
	value := l.rows[index][column]
	runes := []rune(value.Text)
	total := int64(len(runes))
	start := min(offset, total)
	end := start + min(int64(units), total-start)
	return &contract.FieldChunk{Text: string(runes[start:end]), Null: value.Kind == contract.Null, Offset: offset, NextOffset: end, TotalUnits: total, HasMore: end < total}, ctx.Err()
}
