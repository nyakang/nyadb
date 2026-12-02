package milvus

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"slices"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type dataIdentity struct {
	Object         contract.ObjectRef
	Names          []string
	Digest, Schema string
	ID             contract.Cell
	Fingerprints   []string
	Signature      string
}

func recordFingerprints(record dataRecord) ([]string, error) {
	hashes := make([]string, len(record.values))
	for i, value := range record.values {
		if value.Kind == contract.JSON {
			// UseNumber preserves native int64 metadata without float64 rounding.
			var v any
			if decode([]byte(value.Text), &v) != nil {
				return nil, ErrProtocol
			}
			raw, e := json.Marshal(v)
			if e != nil {
				return nil, ErrProtocol
			}
			value.Text = string(raw)
		}
		raw, e := json.Marshal(value)
		if e != nil {
			return nil, e
		}
		hash := sha256.Sum256(raw)
		hashes[i] = hex.EncodeToString(hash[:])
	}
	return hashes, nil
}
func (l *dataLease) snapshot(record dataRecord, names []string) (*contract.RowSnapshot, error) {
	hashes, e := recordFingerprints(record)
	if e != nil {
		return nil, e
	}
	l.mu.Lock()
	schema := l.schemaHash
	l.mu.Unlock()
	identity := dataIdentity{Object: l.object, ID: record.id, Names: slices.Clone(names), Digest: record.digest, Schema: schema, Fingerprints: hashes}
	identity.Signature = l.sign(identity)
	raw, e := json.Marshal(identity)
	if e != nil || len(raw) > 64<<10 {
		return nil, ErrBounds
	}
	snapshot := &contract.RowSnapshot{Mode: "fingerprints", Columns: slices.Clone(names), Ref: contract.RowRef{Object: l.object, Database: l.object.Catalog, Table: l.object.Name, Columns: []string{"_milvus_record_identity"}, Values: [][]byte{raw}, TypedValues: []contract.Cell{identity.ID}}}
	l.mu.Lock()
	snapshot.Metadata = l.schemaHash
	l.mu.Unlock()
	for i, hash := range hashes {
		if record.values[i].Kind == contract.Null {
			snapshot.Fingerprints = append(snapshot.Fingerprints, nil)
		} else {
			snapshot.Fingerprints = append(snapshot.Fingerprints, &hash)
		}
	}
	return snapshot, nil
}
func (l *dataLease) preview(record dataRecord, names []string, budget *int) ([]contract.DataCell, *contract.RowSnapshot, error) {
	snapshot, e := l.snapshot(record, names)
	if e != nil {
		return nil, nil, e
	}
	*budget -= len(snapshot.Ref.Values[0])*2 + 1024
	row := make([]contract.DataCell, len(record.values))
	for i, value := range record.values {
		runes := []rune(value.Text)
		if len(runes) > 1024 {
			value.Text = string(runes[:1024])
			value.Truncated = true
		}
		*budget -= len(value.Text)*2 + 256
		if *budget < 0 {
			return nil, nil, ErrBounds
		}
		row[i] = contract.DataCell{Text: value.Text, Null: value.Kind == contract.Null, Truncated: value.Truncated, Value: &value}
	}
	return row, snapshot, nil
}
func (l *dataLease) decodeRef(ref contract.RowRef) (dataIdentity, error) {
	var identity dataIdentity
	if ref.Object != l.object || (ref.Database != "" && ref.Database != l.object.Catalog) || ref.Table != l.object.Name || !slices.Equal(ref.Columns, []string{"_milvus_record_identity"}) || len(ref.Values) != 1 || len(ref.Values[0]) > 64<<10 || decode(bytes.Clone(ref.Values[0]), &identity) != nil {
		return identity, ErrInvalid
	}
	signature := identity.Signature
	identity.Signature = ""
	expected := l.sign(identity)
	identity.Signature = signature
	if !hmac.Equal([]byte(signature), []byte(expected)) || identity.Object != l.object || len(identity.Names) == 0 || len(identity.Names) > 4096 || len(identity.Fingerprints) != len(identity.Names) || (identity.ID.Kind != contract.Text && identity.ID.Kind != contract.Integer) || !reflect.DeepEqual(ref.TypedValues, []contract.Cell{identity.ID}) {
		return identity, ErrInvalid
	}
	return identity, nil
}
func (l *dataLease) originalRecord(ctx context.Context, c *Client, identity dataIdentity) (dataRecord, error) {
	return l.observeOriginalRecord(ctx, c, identity, nil)
}
func (l *dataLease) observeOriginalRecord(ctx context.Context, c *Client, identity dataIdentity, observations *[]Receipt) (dataRecord, error) {
	collection, before, e := l.original(c, ctx)
	observeWriteRead(observations, before)
	if e != nil {
		return dataRecord{}, e
	}
	l.mu.Lock()
	schema := l.schemaHash
	l.mu.Unlock()
	if schema != identity.Schema {
		return dataRecord{}, contract.ErrDataConflict
	}
	key := ""
	for _, f := range collection.Fields {
		if f.PrimaryKey {
			key = f.Name
		}
	}
	var id any = identity.ID.Text
	if identity.ID.Kind == contract.Integer {
		id = json.Number(identity.ID.Text)
	}
	literal, e := json.Marshal(id)
	if e != nil {
		return dataRecord{}, ErrInvalid
	}
	r, e := c.native(ctx, "entities/query", map[string]any{"dbName": l.object.Catalog, "collectionName": l.object.Name, "filter": key + " == " + string(literal), "limit": 2, "outputFields": []string{"*"}, "consistencyLevel": "Strong"})
	observeWriteRead(observations, r)
	if e != nil {
		return dataRecord{}, e
	}
	records, _, e := parseDataRecords(r.Body, collection, identity.Names, 2)
	if e != nil {
		return dataRecord{}, e
	}
	if len(records) != 1 || !reflect.DeepEqual(records[0].id, identity.ID) || records[0].digest != identity.Digest {
		return dataRecord{}, contract.ErrDataConflict
	}
	_, after, e := l.original(c, ctx)
	observeWriteRead(observations, after)
	if e != nil {
		return dataRecord{}, e
	}
	return records[0], ctx.Err()
}

func (l *dataLease) row(ctx context.Context, id int64, db, name string, ref contract.RowRef) (*contract.DataRow, error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	identity, e := l.decodeRef(ref)
	if e != nil {
		return nil, e
	}
	c, closeClient, e := l.client(ctx)
	if e != nil {
		return nil, e
	}
	defer closeClient()
	names := identity.Names
	record, e := l.originalRecord(ctx, c, identity)
	if e != nil {
		return nil, e
	}
	total := 0
	for _, v := range record.values {
		total += len(v.Text) + len(v.Bytes)
	}
	if total > 1<<20 {
		return nil, ErrBounds
	}
	snapshot, e := l.snapshot(record, names)
	if e != nil {
		return nil, e
	}
	snapshot.Ref.Database = db
	preview, e := l.snapshot(record, names)
	if e != nil {
		return nil, e
	}
	preview.Ref.Database = db
	snapshot.Mode, snapshot.Original = "values", slices.Clone(record.values)
	collection, _, e := l.original(c, ctx)
	if e != nil {
		return nil, e
	}
	out := &contract.DataRow{Columns: dataColumns(collection, names), Snapshot: snapshot, PreviewSnapshot: preview, Values: map[string]contract.DataValue{}}
	for i, v := range record.values {
		out.Values[names[i]] = contract.DataValue{Kind: v.Kind, Text: v.Text, Null: v.Kind == contract.Null}
	}
	return out, ctx.Err()
}
func (l *dataLease) chunk(ctx context.Context, id int64, db, name, field string, ref contract.RowRef, offset int64, units int) (*contract.FieldChunk, error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	if offset < 0 || units < 1 || units > 1024 {
		return nil, ErrBounds
	}
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	identity, e := l.decodeRef(ref)
	if e != nil {
		return nil, e
	}
	c, closeClient, e := l.client(ctx)
	if e != nil {
		return nil, e
	}
	defer closeClient()
	names := identity.Names
	record, e := l.originalRecord(ctx, c, identity)
	if e != nil {
		return nil, e
	}
	column := slices.Index(names, field)
	if column < 0 {
		return nil, contract.ErrUnsupported
	}
	value := record.values[column]
	runes := []rune(value.Text)
	total := int64(len(runes))
	start := min(offset, total)
	end := start + min(int64(units), total-start)
	return &contract.FieldChunk{Text: string(runes[start:end]), Null: value.Kind == contract.Null, Offset: offset, NextOffset: end, TotalUnits: total, HasMore: end < total}, ctx.Err()
}
