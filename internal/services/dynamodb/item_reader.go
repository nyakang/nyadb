package dynamodb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
)

var ErrMetadataChanged = errors.New("DynamoDB table observation changed; reopen the original read explicitly")

type ItemRecord struct {
	Native, Document, Key json.RawMessage
	// Secondary index projections may omit user fields. Such records must not
	// become replacement-write drafts without an explicit full-item read.
	Complete bool
}

func (r ItemRecord) Clone() ItemRecord {
	r.Native = bytes.Clone(r.Native)
	r.Document = bytes.Clone(r.Document)
	r.Key = bytes.Clone(r.Key)
	return r
}

// ItemCursor is an in-session continuation for exactly one captured reader.
// Its native key is private; export/restart recovery is a separate contract.
type ItemCursor struct {
	owner *ItemReader
	key   json.RawMessage
	seen  map[[32]byte]bool
}

func (c *ItemCursor) Clone() *ItemCursor {
	if c == nil {
		return nil
	}
	out := *c
	out.key = bytes.Clone(c.key)
	out.seen = make(map[[32]byte]bool, len(c.seen))
	for k, v := range c.seen {
		out.seen[k] = v
	}
	return &out
}
func (c *ItemCursor) NativeKey() json.RawMessage {
	if c == nil {
		return nil
	}
	return bytes.Clone(c.key)
}

type ItemPage struct {
	Records   []ItemRecord
	Next      *ItemCursor
	Receipts  []Receipt
	Evaluated uint64
	// More and Complete describe traversal, not a transactionally stable snapshot.
	Complete bool
}

type ItemReader struct {
	mu            sync.Mutex
	client        *Client
	table         Table
	request       Request
	completeItems bool
	cursorKeys    []Key
}

// NewItemReader captures a complete native Query/Scan selection. Expressions are
// native DynamoDB expressions, not SQL; compilation of DBX filters is separate.
// ProjectionExpression/Select are deliberately unavailable for complete items.
func NewItemReader(client *Client, table Table, request Request) (*ItemReader, error) {
	if client == nil || !validTableName(table.Name) || (request.Operation != "Query" && request.Operation != "Scan") {
		return nil, ErrInvalid
	}
	var body map[string]json.RawMessage
	if decodeNativeJSON(request.Body, &body, RequestLimit) != nil || body == nil {
		return nil, ErrInvalid
	}
	var name, index, condition string
	consistent := false
	for k, v := range body {
		switch k {
		case "TableName":
			if json.Unmarshal(v, &name) != nil {
				return nil, ErrInvalid
			}
		case "IndexName":
			if json.Unmarshal(v, &index) != nil || !validTableName(index) {
				return nil, ErrInvalid
			}
		case "KeyConditionExpression":
			if request.Operation != "Query" || json.Unmarshal(v, &condition) != nil || condition == "" {
				return nil, ErrInvalid
			}
		case "FilterExpression":
			var text string
			if json.Unmarshal(v, &text) != nil || text == "" {
				return nil, ErrInvalid
			}
		case "ConsistentRead":
			if json.Unmarshal(v, &consistent) != nil || bytes.Equal(v, []byte("null")) {
				return nil, ErrInvalid
			}
		case "ScanIndexForward":
			var forward bool
			if request.Operation != "Query" || json.Unmarshal(v, &forward) != nil || bytes.Equal(v, []byte("null")) {
				return nil, ErrInvalid
			}
		case "ExpressionAttributeNames":
			var names map[string]string
			if json.Unmarshal(v, &names) != nil || len(names) == 0 {
				return nil, ErrInvalid
			}
			for alias, n := range names {
				if len(alias) < 2 || alias[0] != '#' || !attributeName(n) {
					return nil, ErrInvalid
				}
			}
		case "ExpressionAttributeValues":
			var values map[string]any
			if decodeNativeJSON(v, &values, DocumentLimit) != nil || len(values) == 0 {
				return nil, ErrInvalid
			}
			for alias := range values {
				if len(alias) < 2 || alias[0] != ':' {
					return nil, ErrInvalid
				}
			}
			if _, e := nativeMap(values, 0); e != nil {
				return nil, e
			}
		default:
			return nil, ErrInvalid
		}
	}
	if name != table.Name || (request.Operation == "Query" && condition == "") {
		return nil, ErrInvalid
	}
	keys := []Key{table.PartitionKey}
	if table.SortKey != nil {
		keys = append(keys, *table.SortKey)
	}
	complete := true
	if index != "" {
		found := false
		for _, i := range table.Indexes {
			if i.Name != index {
				continue
			}
			found = true
			if consistent && i.Kind == "global" {
				return nil, ErrInvalid
			}
			complete = i.Projection == "ALL"
			keys = append(keys, i.PartitionKey)
			if i.SortKey != nil {
				keys = append(keys, *i.SortKey)
			}
		}
		if !found {
			return nil, ErrInvalid
		}
	}
	for _, k := range keys {
		if !attributeName(k.Name) || (k.Type != "S" && k.Type != "N" && k.Type != "B") {
			return nil, ErrInvalid
		}
	}
	return &ItemReader{client: client, table: table.Clone(), request: request.Clone(), completeItems: complete, cursorKeys: keys}, nil
}

func tableReadIdentity(t Table) []byte {
	value := struct {
		Name, ARN, ID, Created string
		Partition              Key
		Sort                   *Key
		Indexes                []Index
	}{t.Name, t.ARN, t.NativeID, string(t.Created), t.PartitionKey, t.SortKey, append([]Index{}, t.Indexes...)}
	raw, _ := json.Marshal(value)
	return raw
}

func (r *ItemReader) boundary(raw []byte) (json.RawMessage, error) {
	var m map[string]any
	if decodeNativeJSON(raw, &m, 64<<10) != nil || m == nil {
		return nil, ErrProtocol
	}
	if len(m) == 0 {
		return nil, nil
	}
	expected := map[string]string{}
	for _, k := range r.cursorKeys {
		if old := expected[k.Name]; old != "" && old != k.Type {
			return nil, ErrProtocol
		}
		expected[k.Name] = k.Type
	}
	if len(m) != len(expected) {
		return nil, ErrProtocol
	}
	for name, typ := range expected {
		v, ok := m[name].(map[string]any)
		if !ok || len(v) != 1 {
			return nil, ErrProtocol
		}
		s, ok := v[typ].(string)
		if !ok {
			return nil, ErrProtocol
		}
		if _, e := nativeValue(v, 0); e != nil {
			return nil, ErrProtocol
		}
		if typ == "N" {
			id, _ := numberIdentity(s)
			v[typ] = id
		} else if s == "" {
			return nil, ErrProtocol
		}
	}
	// Canonical numeric identities also detect equivalent repeated boundaries.
	return json.Marshal(m)
}

// Read follows empty filtered native pages until capacity, end, or a bounded
// service-page budget. Original receipts remain available on every error. It
// never publishes partial records after transport/protocol/metadata failure.
func (r *ItemReader) Read(ctx context.Context, cursor *ItemCursor, limit int) (ItemPage, error) {
	out := ItemPage{Records: []ItemRecord{}}
	if ctx == nil || limit < 1 || limit > 1000 || cursor != nil && cursor.owner != r {
		return ItemPage{}, ErrInvalid
	}
	if !r.mu.TryLock() {
		return ItemPage{}, ErrBusy
	}
	defer r.mu.Unlock()
	current := cursor.Clone()
	if current == nil {
		current = &ItemCursor{owner: r, seen: map[[32]byte]bool{}}
	}
	failed := func(e error) (ItemPage, error) {
		out.Records = nil
		out.Next = nil
		out.Complete = false
		return out, e
	}
	actual, receipt, err := r.client.Table(ctx, r.table.Name)
	out.Receipts = append(out.Receipts, receipt)
	if err != nil {
		return failed(err)
	}
	if !bytes.Equal(tableReadIdentity(actual), tableReadIdentity(r.table)) {
		return failed(ErrMetadataChanged)
	}
	var request map[string]json.RawMessage
	if decodeNativeJSON(r.request.Body, &request, RequestLimit) != nil {
		return failed(ErrInvalid)
	}
	bytesRead := len(receipt.Body)
	seenRows := map[string]bool{}
	for page := 0; page < 1000; page++ {
		request["Limit"] = json.RawMessage(strconv.Itoa(limit - len(out.Records)))
		if len(current.key) > 0 {
			request["ExclusiveStartKey"] = bytes.Clone(current.key)
		} else {
			delete(request, "ExclusiveStartKey")
		}
		receipt, err := r.client.native(ctx, r.request.Operation, request)
		out.Receipts = append(out.Receipts, receipt)
		bytesRead += len(receipt.Body)
		if err != nil {
			return failed(err)
		}
		if bytesRead > ResponseLimit {
			return failed(ErrBounds)
		}
		var reply struct {
			Items               []json.RawMessage
			Count, ScannedCount *uint64
			LastEvaluatedKey    json.RawMessage
		}
		if decodeNativeJSON(receipt.Body, &reply, ResponseLimit) != nil || reply.Items == nil || reply.Count == nil || reply.ScannedCount == nil || *reply.Count != uint64(len(reply.Items)) || *reply.ScannedCount < *reply.Count || *reply.ScannedCount > uint64(limit-len(out.Records)) || len(reply.Items) > limit-len(out.Records) {
			return failed(ErrProtocol)
		}
		out.Evaluated += *reply.ScannedCount
		for _, raw := range reply.Items {
			doc, e := ItemDocument(raw)
			if e != nil {
				return failed(ErrProtocol)
			}
			key, e := ItemKey(r.table, raw)
			if e != nil {
				return failed(ErrProtocol)
			}
			if seenRows[string(key)] {
				return failed(ErrProtocol)
			}
			seenRows[string(key)] = true
			out.Records = append(out.Records, ItemRecord{Native: bytes.Clone(raw), Document: doc, Key: key, Complete: r.completeItems})
		}
		if len(reply.LastEvaluatedKey) == 0 {
			out.Complete = true
			return out, nil
		}
		canonical, e := r.boundary(reply.LastEvaluatedKey)
		if e != nil {
			return failed(e)
		}
		if canonical == nil {
			out.Complete = true
			return out, nil
		}
		hash := sha256.Sum256(canonical)
		if current.seen[hash] || len(current.seen) >= 4096 {
			return failed(ErrProtocol)
		}
		current.seen[hash] = true
		current.key = bytes.Clone(reply.LastEvaluatedKey)
		if len(out.Records) == limit || page == 999 {
			out.Next = current
			return out, nil
		}
	}
	return failed(ErrBounds)
}
