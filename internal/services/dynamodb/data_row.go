package dynamodb

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"slices"
	"sort"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type dataIdentity struct {
	Object         contract.ObjectRef
	Key            json.RawMessage
	Attributes     []string
	Digest, Schema string
	Complete       bool
	Fingerprints   []string
	Signature      string
}

func fingerprint(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }
func dataColumns() []contract.StructureColumn {
	return []contract.StructureColumn{{Name: "key", Type: "DynamoDB composite key", DataType: "json", ValueKind: contract.JSON, Position: 1}, {Name: "document", Type: "DynamoDB typed document", DataType: "json", ValueKind: contract.JSON, Position: 2}}
}

// Normalize native numeric spelling and unordered sets for original-item checks.
func canonicalAttribute(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	for k, x := range m {
		switch k {
		case "N":
			m[k], _ = numberIdentity(x.(string))
		case "SS", "NS", "BS":
			list := x.([]any)
			values := make([]string, len(list))
			for i, y := range list {
				values[i] = y.(string)
				if k == "NS" {
					values[i], _ = numberIdentity(values[i])
				}
			}
			sort.Strings(values)
			m[k] = values
		case "M":
			for name, y := range x.(map[string]any) {
				x.(map[string]any)[name] = canonicalAttribute(y)
			}
		case "L":
			for i, y := range x.([]any) {
				x.([]any)[i] = canonicalAttribute(y)
			}
		}
	}
	return m
}
func nativeDigest(raw []byte, names []string) (string, error) {
	var m map[string]any
	if _, e := ItemDocument(raw); e != nil {
		return "", e
	}
	if decodeNativeJSON(raw, &m, DocumentLimit) != nil {
		return "", ErrProtocol
	}
	selected := map[string]any{}
	for _, name := range names {
		v, ok := m[name]
		if !ok {
			return "", contract.ErrDataConflict
		}
		selected[name] = canonicalAttribute(v)
	}
	value, _ := json.Marshal(selected)
	return fingerprint(value), nil
}
func recordValues(r ItemRecord) ([]contract.Cell, error) {
	key, e := ItemDocument(r.Key)
	if e != nil {
		return nil, e
	}
	return []contract.Cell{{Kind: contract.JSON, Text: string(key)}, {Kind: contract.JSON, Text: string(r.Document)}}, nil
}
func (l *dataLease) snapshot(r ItemRecord) (*contract.RowSnapshot, error) {
	var attrs map[string]json.RawMessage
	if decodeNativeJSON(r.Native, &attrs, DocumentLimit) != nil {
		return nil, ErrProtocol
	}
	names := keysRaw(attrs)
	digest, e := nativeDigest(r.Native, names)
	if e != nil {
		return nil, e
	}
	values, e := recordValues(r)
	if e != nil {
		return nil, e
	}
	hashes := make([]string, len(values))
	for i, c := range values {
		raw, _ := json.Marshal(c)
		hashes[i] = fingerprint(raw)
	}
	l.mu.Lock()
	schema := fingerprint(tableReadIdentity(*l.table))
	l.mu.Unlock()
	identity := dataIdentity{Object: l.object, Key: bytes.Clone(r.Key), Attributes: names, Digest: digest, Schema: schema, Complete: r.Complete, Fingerprints: hashes}
	identity.Signature = l.sign(identity)
	raw, _ := json.Marshal(identity)
	if len(raw) > 64<<10 {
		return nil, ErrBounds
	}
	out := &contract.RowSnapshot{Mode: "fingerprints", Columns: []string{"key", "document"}, Metadata: schema, Ref: contract.RowRef{Object: l.object, Database: l.object.Catalog, Table: l.object.Name, Columns: []string{"_dynamodb_item_identity"}, Values: [][]byte{raw}, TypedValues: []contract.Cell{values[0]}}}
	for _, hash := range hashes {
		out.Fingerprints = append(out.Fingerprints, &hash)
	}
	return out, nil
}
func keysRaw(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for n := range m {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
func (l *dataLease) preview(r ItemRecord, budget *int) ([]contract.DataCell, *contract.RowSnapshot, error) {
	snapshot, e := l.snapshot(r)
	if e != nil {
		return nil, nil, e
	}
	values, e := recordValues(r)
	if e != nil {
		return nil, nil, e
	}
	*budget -= len(snapshot.Ref.Values[0])*2 + 1024
	row := make([]contract.DataCell, len(values))
	for i, c := range values {
		runes := []rune(c.Text)
		if len(runes) > 1024 {
			c.Text = string(runes[:1024])
			c.Truncated = true
		}
		*budget -= len(c.Text)*2 + 256
		if *budget < 0 {
			return nil, nil, ErrBounds
		}
		row[i] = contract.DataCell{Text: c.Text, Truncated: c.Truncated, Value: &c}
	}
	return row, snapshot, nil
}
func (l *dataLease) decodeRef(r contract.RowRef) (dataIdentity, error) {
	var v dataIdentity
	l.mu.Lock()
	closed := l.closed
	l.mu.Unlock()
	if closed {
		return v, contract.ErrRevoked
	}
	if r.Object != l.object || r.Database != l.object.Catalog || r.Table != l.object.Name || !slices.Equal(r.Columns, []string{"_dynamodb_item_identity"}) || len(r.Values) != 1 || len(r.Values[0]) > 64<<10 || decodeNativeJSON(r.Values[0], &v, 64<<10) != nil {
		return v, ErrInvalid
	}
	signature := v.Signature
	v.Signature = ""
	expected := l.sign(v)
	v.Signature = signature
	if !hmac.Equal([]byte(signature), []byte(expected)) || v.Object != l.object || len(v.Attributes) == 0 || len(v.Fingerprints) != 2 {
		return v, ErrInvalid
	}
	key, e := ItemDocument(v.Key)
	if e != nil || !reflect.DeepEqual(r.TypedValues, []contract.Cell{{Kind: contract.JSON, Text: string(key)}}) {
		return v, ErrInvalid
	}
	return v, nil
}
func (l *dataLease) readRow(ctx context.Context, c *Client, ref dataIdentity, receipts *[]Receipt) (ItemRecord, error) {
	t, e := l.original(ctx, c, receipts)
	if e != nil {
		return ItemRecord{}, e
	}
	if ref.Schema != fingerprint(tableReadIdentity(t)) {
		return ItemRecord{}, ErrMetadataChanged
	}
	r, e := c.native(ctx, "GetItem", map[string]any{"TableName": l.object.Name, "Key": ref.Key, "ConsistentRead": true})
	*receipts = append(*receipts, r.Clone())
	if e != nil {
		return ItemRecord{}, e
	}
	var reply map[string]json.RawMessage
	if decodeNativeJSON(r.Body, &reply, ResponseLimit) != nil {
		return ItemRecord{}, ErrProtocol
	}
	raw, ok := reply["Item"]
	if !ok {
		return ItemRecord{}, contract.ErrDataConflict
	}
	doc, e := ItemDocument(raw)
	if e != nil {
		return ItemRecord{}, ErrProtocol
	}
	key, e := ItemKey(t, raw)
	if e != nil || !typedKeyEqual(key, ref.Key) {
		return ItemRecord{}, contract.ErrDataConflict
	}
	digest, e := nativeDigest(raw, ref.Attributes)
	if e != nil || digest != ref.Digest {
		return ItemRecord{}, contract.ErrDataConflict
	}
	if ref.Complete {
		var attrs map[string]json.RawMessage
		_ = json.Unmarshal(raw, &attrs)
		if len(attrs) != len(ref.Attributes) {
			return ItemRecord{}, contract.ErrDataConflict
		}
	}
	if _, e = l.original(ctx, c, receipts); e != nil {
		return ItemRecord{}, e
	}
	return ItemRecord{Native: bytes.Clone(raw), Document: doc, Key: key, Complete: true}, ctx.Err()
}
func typedKeyEqual(a, b []byte) bool {
	var ma, mb map[string]any
	if decodeNativeJSON(a, &ma, 64<<10) != nil || decodeNativeJSON(b, &mb, 64<<10) != nil {
		return false
	}
	for n, v := range ma {
		ma[n] = canonicalAttribute(v)
	}
	for n, v := range mb {
		mb[n] = canonicalAttribute(v)
	}
	return reflect.DeepEqual(ma, mb)
}
func (l *dataLease) row(ctx context.Context, id int64, db, name string, ref contract.RowRef) (out *contract.DataRow, err error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	identity, e := l.decodeRef(ref)
	if e != nil {
		return nil, e
	}
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	var receipts []Receipt
	defer func() { err = l.readFailure(receipts, err) }()
	c, e := l.s.open(ctx)
	if e != nil {
		return nil, e
	}
	defer c.Close()
	record, e := l.readRow(ctx, c, identity, &receipts)
	if e != nil {
		return nil, e
	}
	values, e := recordValues(record)
	if e != nil {
		return nil, e
	}
	if len(values[0].Text)+len(values[1].Text) > DocumentLimit {
		return nil, ErrBounds
	}
	snapshot, e := l.snapshot(record)
	if e != nil {
		return nil, e
	}
	// Preserve the signed original preview separately from a newly complete
	// base-item observation. A projected row must not silently inherit that new
	// row's grants; the host needs explicit promotion before editing/exporting it.
	originalIdentity, _ := json.Marshal(identity)
	originalKey, _ := ItemDocument(identity.Key)
	preview := &contract.RowSnapshot{Mode: "fingerprints", Columns: []string{"key", "document"}, Metadata: identity.Schema, Ref: contract.RowRef{Object: l.object, Database: l.object.Catalog, Table: l.object.Name, Columns: []string{"_dynamodb_item_identity"}, Values: [][]byte{originalIdentity}, TypedValues: []contract.Cell{{Kind: contract.JSON, Text: string(originalKey)}}}}
	for _, hash := range identity.Fingerprints {
		preview.Fingerprints = append(preview.Fingerprints, &hash)
	}
	snapshot.Mode = "values"
	snapshot.Original = values
	out = &contract.DataRow{Columns: dataColumns(), Snapshot: snapshot, PreviewSnapshot: preview, Values: map[string]contract.DataValue{"key": {Kind: contract.JSON, Text: values[0].Text}, "document": {Kind: contract.JSON, Text: values[1].Text}}}
	return out, ctx.Err()
}
func (l *dataLease) chunk(ctx context.Context, id int64, db, name, field string, ref contract.RowRef, offset int64, units int) (out *contract.FieldChunk, err error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	if offset < 0 || units < 1 || units > 1024 {
		return nil, ErrBounds
	}
	if field != "key" && field != "document" {
		return nil, contract.ErrUnsupported
	}
	identity, e := l.decodeRef(ref)
	if e != nil {
		return nil, e
	}
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	var receipts []Receipt
	defer func() { err = l.readFailure(receipts, err) }()
	c, e := l.s.open(ctx)
	if e != nil {
		return nil, e
	}
	defer c.Close()
	record, e := l.readRow(ctx, c, identity, &receipts)
	if e != nil {
		return nil, e
	}
	values, e := recordValues(record)
	if e != nil {
		return nil, e
	}
	value := values[0]
	if field == "document" {
		value = values[1]
	}
	runes := []rune(value.Text)
	total := int64(len(runes))
	start := min(offset, total)
	end := start + min(int64(units), total-start)
	return &contract.FieldChunk{Text: string(runes[start:end]), Offset: offset, NextOffset: end, TotalUnits: total, HasMore: end < total}, ctx.Err()
}
