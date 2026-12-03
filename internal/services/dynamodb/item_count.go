package dynamodb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"math"
)

type ItemCount struct {
	Value    uint64
	Receipts []Receipt
}

// CountItems traverses a separate native Query/Scan COUNT observation. It is
// neither DescribeTable's approximate ItemCount nor a snapshot of previous pages.
func (c *Client) CountItems(ctx context.Context, table Table, filter []byte) (out ItemCount, err error) {
	request, e := CompileRead(table, filter, nil)
	if e != nil {
		return out, e
	}
	reader, e := NewItemReader(c, table, request)
	if e != nil {
		return out, e
	}
	defer func() {
		if err != nil {
			out.Value = 0
		}
	}()
	actual, r, e := c.Table(ctx, table.Name)
	out.Receipts = append(out.Receipts, r)
	if e != nil {
		return out, e
	}
	if !bytes.Equal(tableReadIdentity(actual), tableReadIdentity(table)) {
		return out, ErrMetadataChanged
	}
	var body map[string]json.RawMessage
	_ = json.Unmarshal(request.Body, &body)
	body["Select"] = json.RawMessage(`"COUNT"`)
	body["Limit"] = json.RawMessage(`1000`)
	seen := map[[32]byte]bool{}
	budget := len(r.Body)
	for page := 0; page < 1000; page++ {
		r, e = c.native(ctx, request.Operation, body)
		out.Receipts = append(out.Receipts, r)
		budget += len(r.Body)
		if e != nil {
			return out, e
		}
		if budget > ResponseLimit {
			return out, ErrBounds
		}
		var reply struct {
			Count, ScannedCount *uint64
			LastEvaluatedKey    json.RawMessage
			Items               json.RawMessage
		}
		if decodeNativeJSON(r.Body, &reply, ResponseLimit) != nil || reply.Count == nil || reply.ScannedCount == nil || *reply.Count > *reply.ScannedCount || *reply.ScannedCount > 1000 || len(reply.Items) > 0 {
			return out, ErrProtocol
		}
		if out.Value > math.MaxUint64-*reply.Count {
			return out, ErrBounds
		}
		out.Value += *reply.Count
		if len(reply.LastEvaluatedKey) == 0 {
			return out, ctx.Err()
		}
		key, e := reader.boundary(reply.LastEvaluatedKey)
		if e != nil {
			return out, e
		}
		if key == nil {
			return out, ctx.Err()
		}
		digest := sha256.Sum256(key)
		if seen[digest] {
			return out, ErrProtocol
		}
		seen[digest] = true
		body["ExclusiveStartKey"] = bytes.Clone(reply.LastEvaluatedKey)
	}
	return out, ErrBounds
}
