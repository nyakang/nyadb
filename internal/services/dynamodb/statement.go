package dynamodb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Statement struct {
	Operation, Source, Table, Cursor string
	Limit                            int
	Filter, Sort, Key, Item          json.RawMessage
}

func (s Statement) Clone() Statement {
	s.Filter = bytes.Clone(s.Filter)
	s.Sort = bytes.Clone(s.Sort)
	s.Key = bytes.Clone(s.Key)
	s.Item = bytes.Clone(s.Item)
	return s
}
func (s Statement) ReadOnly() bool { return s.Operation == "read" || s.Operation == "SELECT" }

func ParseStatement(source string) (Statement, error) {
	s := Statement{Source: source}
	if len(source) > RequestLimit || !utf8.ValidString(source) {
		return s, ErrInvalid
	}
	lines := strings.Split(source, "\n")
	header := ""
	start := 0
	for i, line := range lines {
		if strings.TrimSpace(line) != "" {
			header = strings.TrimSpace(line)
			start = i + 1
			break
		}
	}
	if !strings.HasPrefix(strings.ToUpper(header), "DBX DYNAMODB") {
		kind, err := partiqlKind(source)
		s.Operation = kind
		return s, err
	}
	switch strings.ToUpper(header) {
	case "DBX DYNAMODB SCAN", "DBX DYNAMODB QUERY / SCAN":
		s.Operation = "read"
	case "DBX DYNAMODB INSERT ITEM":
		s.Operation = "insert"
	case "DBX DYNAMODB PUT ITEM":
		s.Operation = "put"
	case "DBX DYNAMODB DELETE ITEM":
		s.Operation = "delete"
	default:
		return s, ErrInvalid
	}
	fields := map[string]string{}
	current := ""
	var value strings.Builder
	flush := func() error {
		if current == "" {
			return nil
		}
		v := strings.TrimSpace(value.String())
		if v == "" {
			return ErrInvalid
		}
		if _, exists := fields[current]; exists {
			return ErrInvalid
		}
		fields[current] = v
		value.Reset()
		return nil
	}
	for _, line := range lines[start:] {
		field, rest, found := strings.Cut(line, ":")
		recognized := false
		if found && line != "" && !unicode.IsSpace([]rune(line)[0]) {
			switch strings.TrimSpace(field) {
			case "table", "limit", "filter", "sort", "cursor", "key", "item":
				recognized = true
			}
		}
		if recognized {
			if err := flush(); err != nil {
				return s, err
			}
			current = strings.TrimSpace(field)
			value.WriteString(strings.TrimLeft(rest, " \t"))
		} else if current != "" {
			value.WriteByte('\n')
			value.WriteString(line)
		} else if strings.TrimSpace(line) != "" {
			return s, ErrInvalid
		}
	}
	if err := flush(); err != nil {
		return s, err
	}
	for k, v := range fields {
		switch k {
		case "table":
			if json.Unmarshal([]byte(v), &s.Table) != nil {
				return s, ErrInvalid
			}
			s.Table = strings.TrimSpace(s.Table)
		case "cursor":
			if json.Unmarshal([]byte(v), &s.Cursor) != nil || strings.TrimSpace(s.Cursor) == "" || len(s.Cursor) > 96<<10 {
				return s, ErrInvalid
			}
		case "limit":
			if json.Unmarshal([]byte(v), &s.Limit) != nil || s.Limit <= 0 {
				return s, ErrInvalid
			}
		case "filter", "sort", "key", "item":
			var o map[string]any
			if decodeNativeJSON([]byte(v), &o, DocumentLimit) != nil || o == nil {
				return s, ErrInvalid
			}
			raw := json.RawMessage(v)
			switch k {
			case "filter":
				s.Filter = raw
			case "sort":
				s.Sort = raw
			case "key":
				s.Key = raw
			case "item":
				s.Item = raw
			}
		}
	}
	if !validTableName(s.Table) {
		return s, ErrInvalid
	}
	if s.Operation == "read" {
		if s.Key != nil || s.Item != nil {
			return s, ErrInvalid
		}
	} else {
		if s.Key == nil || s.Filter != nil || s.Sort != nil || s.Limit != 0 || s.Cursor != "" {
			return s, ErrInvalid
		}
		if s.Operation == "delete" && s.Item != nil || s.Operation != "delete" && s.Item == nil {
			return s, ErrInvalid
		}
	}
	return s, nil
}

func decodeDocumentKey(table Table, raw []byte) (json.RawMessage, error) {
	item, err := DocumentItem(raw)
	if err != nil {
		return nil, err
	}
	key, err := ItemKey(table, item)
	if err != nil {
		return nil, err
	}
	var all, only map[string]json.RawMessage
	_ = json.Unmarshal(item, &all)
	_ = json.Unmarshal(key, &only)
	if len(all) != len(only) {
		return nil, ErrInvalid
	}
	return key, nil
}
func canonicalKey(raw []byte) ([]byte, error) {
	var key map[string]map[string]string
	if decodeNativeJSON(raw, &key, 64<<10) != nil {
		return nil, ErrInvalid
	}
	for _, v := range key {
		if number, ok := v["N"]; ok {
			identity, err := numberIdentity(number)
			if err != nil {
				return nil, err
			}
			v["N"] = identity
		}
	}
	return json.Marshal(key)
}

// CompileWrite preserves the reference operations: conditional insert,
// existence-conditioned replacement, atomic key migration, and native delete.
// These conditions are not full-item optimistic compare-and-swap guards.
func CompileWrite(table Table, statement Statement) (Request, error) {
	s := statement.Clone()
	if s.Table != table.Name || s.Operation == "read" || s.Filter != nil || s.Sort != nil || s.Limit != 0 || s.Cursor != "" || s.Operation == "delete" && s.Item != nil {
		return Request{}, ErrInvalid
	}
	oldKey, err := decodeDocumentKey(table, s.Key)
	if err != nil {
		return Request{}, err
	}
	names := map[string]string{"#pk": table.PartitionKey.Name}
	if s.Operation == "delete" {
		body, _ := json.Marshal(map[string]any{"TableName": table.Name, "Key": oldKey, "ReturnValues": "ALL_OLD"})
		return Request{Operation: "DeleteItem", Body: body}, nil
	}
	if s.Operation != "insert" && s.Operation != "put" {
		return Request{}, ErrInvalid
	}
	item, err := DocumentItem(s.Item)
	if err != nil {
		return Request{}, err
	}
	newKey, err := ItemKey(table, item)
	if err != nil {
		return Request{}, err
	}
	oldIdentity, err := canonicalKey(oldKey)
	if err != nil {
		return Request{}, err
	}
	newIdentity, err := canonicalKey(newKey)
	if err != nil {
		return Request{}, err
	}
	same := bytes.Equal(oldIdentity, newIdentity)
	if s.Operation == "insert" && !same {
		return Request{}, ErrInvalid
	}
	if s.Operation == "insert" || same {
		condition := "attribute_exists(#pk)"
		if s.Operation == "insert" {
			condition = "attribute_not_exists(#pk)"
		}
		body, _ := json.Marshal(map[string]any{"TableName": table.Name, "Item": item, "ConditionExpression": condition, "ExpressionAttributeNames": names, "ReturnValues": "ALL_OLD"})
		return Request{Operation: "PutItem", Body: body}, nil
	}
	body, _ := json.Marshal(map[string]any{"TransactItems": []any{map[string]any{"Put": map[string]any{"TableName": table.Name, "Item": item, "ConditionExpression": "attribute_not_exists(#pk)", "ExpressionAttributeNames": names}}, map[string]any{"Delete": map[string]any{"TableName": table.Name, "Key": oldKey, "ConditionExpression": "attribute_exists(#pk)", "ExpressionAttributeNames": names}}}})
	return Request{Operation: "TransactWriteItems", Body: body}, nil
}

// ExecuteStatement runs the captured text. A DBX cursor in text is explicit
// native input; it is validated against this table/index selection. Automatic
// workbench continuations remain private ItemCursor values owned by a reader.
func (c *Client) ExecuteStatement(ctx context.Context, source string, maxRows int) (ExecutionResult, error) {
	out := ExecutionResult{AffectedRows: -1, Documents: []json.RawMessage{}}
	s, err := ParseStatement(source)
	if err != nil {
		return out, err
	}
	if maxRows < 1 || maxRows > 100000 {
		return out, ErrInvalid
	}
	out.ReadOnly = s.ReadOnly()
	if s.Table == "" {
		body, _ := json.Marshal(map[string]string{"Statement": s.Source})
		return c.ExecutePartiQL(ctx, Request{Operation: "ExecuteStatement", Body: body}, maxRows)
	}
	table, r, err := c.Table(ctx, s.Table)
	out.Receipts = append(out.Receipts, r)
	if err != nil {
		return out, err
	}
	if s.Operation == "read" {
		request, err := CompileRead(table, s.Filter, s.Sort)
		if err != nil {
			return out, err
		}
		reader, err := NewItemReader(c, table, request)
		if err != nil {
			return out, err
		}
		var cursor *ItemCursor
		if s.Cursor != "" {
			boundary, e := base64.StdEncoding.Strict().DecodeString(s.Cursor)
			if e != nil {
				return out, ErrInvalid
			}
			canonical, e := reader.boundary(boundary)
			if e != nil || canonical == nil {
				return out, ErrInvalid
			}
			cursor = &ItemCursor{owner: reader, key: bytes.Clone(boundary), seen: map[[32]byte]bool{sha256.Sum256(canonical): true}}
		}
		limit := min(maxRows, 1000)
		if s.Limit > 0 {
			limit = min(limit, s.Limit)
		}
		page, err := reader.Read(ctx, cursor, limit)
		out.Receipts = append(out.Receipts, page.Receipts...)
		if err != nil {
			out.Documents = nil
			out.Incomplete = true
			return out, err
		}
		for _, record := range page.Records {
			out.Documents = append(out.Documents, bytes.Clone(record.Document))
		}
		out.Incomplete = !page.Complete
		out.NextKey = page.Next.NativeKey()
		return out, nil
	}
	request, err := CompileWrite(table, s)
	if err != nil {
		return out, err
	}
	r, err = c.Do(ctx, request)
	out.Receipts = append(out.Receipts, r)
	if err == nil {
		if request.Operation == "DeleteItem" {
			var result map[string]json.RawMessage
			_ = json.Unmarshal(r.Body, &result)
			if len(result["Attributes"]) > 0 {
				out.AffectedRows = 1
			} else {
				out.AffectedRows = 0
			}
		} else {
			out.AffectedRows = 1
		}
	}
	return out, err
}
