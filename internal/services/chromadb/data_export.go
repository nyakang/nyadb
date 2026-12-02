package chromadb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"slices"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// Exports traverse native live offsets. A bounded ID set rejects observed
// duplicates, but cannot detect all omissions caused by concurrent mutations.
// Neither a completed traversal nor a count is a database snapshot.
func (l *dataLease) stream(ctx context.Context, id int64, db, name string, o contract.DataOptions, sink func(dataRecord) error) error {
	if e := l.identity(id, db, name); e != nil {
		return e
	}
	if o.Object != l.object || o.Offset != 0 || sink == nil {
		return contract.ErrUnsupported
	}
	query, e := dataQuery(o)
	if e != nil {
		return e
	}
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return e
	}
	defer done()
	c, closeClient, e := l.client(ctx)
	if e != nil {
		return e
	}
	defer closeClient()
	seen := make(map[[32]byte]struct{})
	const batch = 200
	for offset := 0; ; offset += batch {
		if e = ctx.Err(); e != nil {
			return e
		}
		if _, _, e = l.original(c, ctx); e != nil {
			return e
		}
		request := map[string]any{"include": dataInclude(), "offset": offset, "limit": batch}
		for key, value := range query {
			request[key] = value
		}
		body, _ := json.Marshal(request)
		receipt, e := c.Records(ctx, Collection{ID: l.object.Name, Tenant: l.object.Catalog, Database: l.object.Schema}, "get", body)
		if e != nil {
			return e
		}
		records, e := parseDataRecords(receipt.Body, batch)
		if e != nil {
			return e
		}
		for _, record := range records {
			if e = ctx.Err(); e != nil {
				return e
			}
			hash := sha256.Sum256([]byte(record.values[0].Text))
			if _, exists := seen[hash]; exists {
				return contract.ErrDataConflict
			}
			if len(seen) >= 1<<20 {
				return ErrBounds
			}
			seen[hash] = struct{}{}
			if e = sink(record); e != nil {
				return e
			}
		}
		if len(records) < batch {
			if _, _, e = l.original(c, ctx); e != nil {
				return e
			}
			return ctx.Err()
		}
	}
}
func (l *dataLease) exportRows(ctx context.Context, id int64, db, name string, o contract.DataOptions, fields []string, sink func([]contract.DataValue) error) error {
	if sink == nil {
		return ErrInvalid
	}
	fields = slices.Clone(fields)
	if len(fields) == 0 {
		fields = slices.Clone(dataNames)
	}
	if len(fields) > len(dataNames) {
		return contract.ErrUnsupported
	}
	indices := make([]int, len(fields))
	seen := map[string]bool{}
	for i, field := range fields {
		indices[i] = slices.Index(dataNames, field)
		if indices[i] < 0 || seen[field] {
			return contract.ErrUnsupported
		}
		seen[field] = true
	}
	return l.stream(ctx, id, db, name, o, func(record dataRecord) error {
		values := make([]contract.DataValue, len(indices))
		for i, column := range indices {
			v := record.values[column]
			values[i] = contract.DataValue{Kind: v.Kind, Text: v.Text, Null: v.Kind == contract.Null}
		}
		return sink(values)
	})
}
func recordJSON(record dataRecord) ([]byte, error) {
	values := make(map[string]any, len(dataNames))
	for i, v := range record.values {
		switch v.Kind {
		case contract.Null:
			values[dataNames[i]] = nil
		case contract.Text:
			values[dataNames[i]] = v.Text
		case contract.JSON:
			values[dataNames[i]] = json.RawMessage(v.Text)
		default:
			return nil, ErrProtocol
		}
	}
	return json.Marshal(values)
}
func (l *dataLease) jsonl(ctx context.Context, object contract.ObjectRef, w io.Writer) error {
	if object != l.object || w == nil {
		return ErrInvalid
	}
	return l.stream(ctx, object.ProfileID, object.Schema, object.Name, contract.DataOptions{Object: object}, func(record dataRecord) error {
		raw, e := recordJSON(record)
		if e != nil {
			return e
		}
		var line bytes.Buffer
		if e = json.Compact(&line, raw); e != nil {
			return ErrProtocol
		}
		line.WriteByte('\n')
		data := line.Bytes()
		n, e := w.Write(data)
		if e == nil && n != len(data) {
			return io.ErrShortWrite
		}
		return e
	})
}
