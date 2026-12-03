package dynamodb

import (
	"bytes"
	"context"
	"encoding/json"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/jsondocument"
)

const metadataLimit = 4096

type Key struct{ Name, Type string }
type Index struct {
	Name, Kind, Status, Projection string
	PartitionKey                   Key
	SortKey                        *Key
	NonKeyAttributes               []string
}

// Table is a fresh native observation. Counts are the server's approximate
// statistics. ARN/name/creation time are not a transactional incarnation guard.
// NativeID is empty when the service does not return TableId (including Local).
type Table struct {
	Name, ARN, NativeID, Status string
	Created                     json.Number
	ItemCount, SizeBytes        uint64
	PartitionKey                Key
	SortKey                     *Key
	Indexes                     []Index
	Original                    json.RawMessage
}

func (t Table) Clone() Table {
	t.Original = bytes.Clone(t.Original)
	if t.SortKey != nil {
		key := *t.SortKey
		t.SortKey = &key
	}
	t.Indexes = append([]Index(nil), t.Indexes...)
	for i := range t.Indexes {
		x := &t.Indexes[i]
		x.NonKeyAttributes = append([]string(nil), x.NonKeyAttributes...)
		if x.SortKey != nil {
			key := *x.SortKey
			x.SortKey = &key
		}
	}
	return t
}

func validTableName(name string) bool {
	if len(name) < 3 || len(name) > 255 {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

func attributeName(name string) bool {
	return name != "" && len(name) <= 65535 && utf8.ValidString(name)
}

func (c *Client) native(ctx context.Context, operation string, value any) (Receipt, error) {
	body, err := json.Marshal(value)
	if err != nil {
		return Receipt{}, ErrInvalid
	}
	return c.Do(ctx, Request{Operation: operation, Body: body})
}

// Tables returns only a complete bounded traversal. Receipts include every
// attempted page on error; partial names are never published as a complete list.
// Pagination is not a snapshot of concurrent table creation/deletion.
func (c *Client) Tables(ctx context.Context, pageSize int) ([]string, []Receipt, error) {
	if pageSize < 1 || pageSize > 100 {
		return nil, nil, ErrInvalid
	}
	names := []string{}
	var receipts []Receipt
	seen := map[string]bool{}
	start := ""
	bytesRead := 0
	for page := 0; page < metadataLimit+1; page++ {
		body := map[string]any{"Limit": pageSize}
		if start != "" {
			body["ExclusiveStartTableName"] = start
		}
		r, err := c.native(ctx, "ListTables", body)
		receipts = append(receipts, r)
		bytesRead += len(r.Body)
		if bytesRead > ResponseLimit {
			return nil, receipts, ErrBounds
		}
		if err != nil {
			return nil, receipts, err
		}
		var reply struct {
			TableNames             []string
			LastEvaluatedTableName string
		}
		if jsondocument.Decode(r.Body, &reply, ResponseLimit) != nil || reply.TableNames == nil || len(reply.TableNames) > pageSize {
			return nil, receipts, ErrProtocol
		}
		previous := start
		for _, name := range reply.TableNames {
			if !validTableName(name) || seen[name] || name <= previous {
				return nil, receipts, ErrProtocol
			}
			seen[name] = true
			names = append(names, name)
			previous = name
		}
		if len(names) > metadataLimit {
			return nil, receipts, ErrBounds
		}
		next := reply.LastEvaluatedTableName
		if next == "" {
			sort.Slice(names, func(i, j int) bool {
				a, b := strings.ToLower(names[i]), strings.ToLower(names[j])
				if a == b {
					return names[i] < names[j]
				}
				return a < b
			})
			return names, receipts, nil
		}
		if !validTableName(next) || next <= start || len(reply.TableNames) == 0 || next != previous {
			return nil, receipts, ErrProtocol
		}
		start = next
	}
	return nil, receipts, ErrBounds
}

type nativeKey struct{ AttributeName, KeyType string }
type nativeIndex struct {
	IndexName, IndexStatus string
	KeySchema              []nativeKey
	Projection             struct {
		ProjectionType   string
		NonKeyAttributes []string
	}
}

func parseKeys(schema []nativeKey, types map[string]string) (Key, *Key, error) {
	var hash, sortKey *Key
	if len(schema) < 1 || len(schema) > 2 {
		return Key{}, nil, ErrProtocol
	}
	for _, k := range schema {
		typ := types[k.AttributeName]
		if !attributeName(k.AttributeName) || (typ != "S" && typ != "N" && typ != "B") {
			return Key{}, nil, ErrProtocol
		}
		key := &Key{Name: k.AttributeName, Type: typ}
		switch k.KeyType {
		case "HASH":
			if hash != nil {
				return Key{}, nil, ErrProtocol
			}
			hash = key
		case "RANGE":
			if sortKey != nil {
				return Key{}, nil, ErrProtocol
			}
			sortKey = key
		default:
			return Key{}, nil, ErrProtocol
		}
	}
	if hash == nil || (sortKey != nil && hash.Name == sortKey.Name) {
		return Key{}, nil, ErrProtocol
	}
	return *hash, sortKey, nil
}

// Table reads DescribeTable on every call, retaining the complete native table
// definition alongside its projection. It never reuses a name-based cache.
func (c *Client) Table(ctx context.Context, name string) (Table, Receipt, error) {
	if !validTableName(name) {
		return Table{}, Receipt{}, ErrInvalid
	}
	r, err := c.native(ctx, "DescribeTable", map[string]string{"TableName": name})
	if err != nil {
		return Table{}, r, err
	}
	t, err := parseTable(r.Body, name)
	return t, r, err
}

func parseTable(body []byte, name string) (Table, error) {
	var envelope struct{ Table json.RawMessage }
	if jsondocument.Decode(body, &envelope, ResponseLimit) != nil || len(envelope.Table) == 0 || bytes.Equal(envelope.Table, []byte("null")) {
		return Table{}, ErrProtocol
	}
	var raw struct {
		TableName, TableArn, TableId, TableStatus string
		CreationDateTime                          json.Number
		ItemCount, TableSizeBytes                 *uint64
		AttributeDefinitions                      []struct{ AttributeName, AttributeType string }
		KeySchema                                 []nativeKey
		GlobalSecondaryIndexes                    []nativeIndex
		LocalSecondaryIndexes                     []nativeIndex
	}
	if jsondocument.Decode(envelope.Table, &raw, ResponseLimit) != nil || raw.TableName != name || raw.TableStatus == "" || raw.ItemCount == nil || raw.TableSizeBytes == nil {
		return Table{}, ErrProtocol
	}
	types := map[string]string{}
	for _, d := range raw.AttributeDefinitions {
		if !attributeName(d.AttributeName) || types[d.AttributeName] != "" || (d.AttributeType != "S" && d.AttributeType != "N" && d.AttributeType != "B") {
			return Table{}, ErrProtocol
		}
		types[d.AttributeName] = d.AttributeType
	}
	hash, sk, err := parseKeys(raw.KeySchema, types)
	if err != nil {
		return Table{}, err
	}
	t := Table{Name: name, ARN: raw.TableArn, NativeID: raw.TableId, Status: raw.TableStatus, Created: raw.CreationDateTime, ItemCount: *raw.ItemCount, SizeBytes: *raw.TableSizeBytes, PartitionKey: hash, SortKey: sk, Indexes: []Index{}, Original: bytes.Clone(envelope.Table)}
	seen := map[string]bool{}
	for _, group := range []struct {
		kind string
		rows []nativeIndex
	}{{"global", raw.GlobalSecondaryIndexes}, {"local", raw.LocalSecondaryIndexes}} {
		for _, v := range group.rows {
			if !validTableName(v.IndexName) || seen[v.IndexName] {
				return Table{}, ErrProtocol
			}
			seen[v.IndexName] = true
			hash, sk, err := parseKeys(v.KeySchema, types)
			if err != nil || (group.kind == "local" && (hash != t.PartitionKey || sk == nil || t.SortKey == nil)) {
				return Table{}, ErrProtocol
			}
			attrs := v.Projection.NonKeyAttributes
			switch v.Projection.ProjectionType {
			case "ALL", "KEYS_ONLY":
				if len(attrs) != 0 {
					return Table{}, ErrProtocol
				}
			case "INCLUDE":
				if len(attrs) == 0 || len(attrs) > 20 {
					return Table{}, ErrProtocol
				}
			default:
				return Table{}, ErrProtocol
			}
			unique := map[string]bool{}
			for _, attr := range attrs {
				if !attributeName(attr) || unique[attr] {
					return Table{}, ErrProtocol
				}
				unique[attr] = true
			}
			t.Indexes = append(t.Indexes, Index{Name: v.IndexName, Kind: group.kind, Status: v.IndexStatus, Projection: v.Projection.ProjectionType, PartitionKey: hash, SortKey: sk, NonKeyAttributes: append([]string(nil), attrs...)})
		}
	}
	sort.Slice(t.Indexes, func(i, j int) bool {
		a, b := strings.ToLower(t.Indexes[i].Name), strings.ToLower(t.Indexes[j].Name)
		if a == b {
			return t.Indexes[i].Name < t.Indexes[j].Name
		}
		return a < b
	})
	return t, nil
}
