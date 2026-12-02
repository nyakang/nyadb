package influxdb3

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Field preserves native property order and the original JSON value token.
// A missing field is NOT a schema declaration; InfluxDB can omit NULL columns.
type Field struct {
	Name  string
	Value json.RawMessage
}
type Row []Field

func (r Row) Get(name string) (json.RawMessage, bool) {
	for _, f := range r {
		if f.Name == name {
			return bytes.Clone(f.Value), true
		}
	}
	return nil, false
}
func validText(s string) bool {
	return utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}
func decodeRows(body []byte) ([]Row, error) {
	if !utf8.Valid(body) {
		return nil, ErrProtocol
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	tok, e := d.Token()
	if e != nil || tok != json.Delim('[') {
		return nil, ErrProtocol
	}
	rows := []Row{}
	for d.More() {
		if len(rows) >= RowLimit {
			return nil, ErrBounds
		}
		tok, e = d.Token()
		if e != nil || tok != json.Delim('{') {
			return nil, ErrProtocol
		}
		row := Row{}
		seen := map[string]bool{}
		for d.More() {
			tok, e = d.Token()
			name, ok := tok.(string)
			if e != nil || !ok || name == "" || len(name) > 4096 || !validText(name) || seen[name] {
				return nil, ErrProtocol
			}
			if len(row) >= 4096 {
				return nil, ErrBounds
			}
			seen[name] = true
			var raw json.RawMessage
			if d.Decode(&raw) != nil {
				return nil, ErrProtocol
			}
			row = append(row, Field{Name: name, Value: raw})
		}
		tok, e = d.Token()
		if e != nil || tok != json.Delim('}') {
			return nil, ErrProtocol
		}
		rows = append(rows, row)
	}
	tok, e = d.Token()
	if e != nil || tok != json.Delim(']') {
		return nil, ErrProtocol
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, ErrProtocol
	}
	return rows, nil
}

// Query sends SQL unchanged to the native query-only HTTP route. No LIMIT,
// timestamp conversion, NULL completion, retry or cross-database fallback is
// applied. Projection/streaming limits belong to a later workspace integration.
func (c *Client) Query(ctx context.Context, database, sql string) ([]Row, Receipt, error) {
	if !validIdentity(database) || sql == "" || len(sql) > RequestLimit || !utf8.ValidString(sql) || strings.ContainsRune(sql, 0) {
		return nil, Receipt{}, ErrInvalid
	}
	body, e := json.Marshal(struct {
		Database string `json:"db"`
		SQL      string `json:"q"`
		Format   string `json:"format"`
	}{database, sql, "json"})
	if e != nil {
		return nil, Receipt{}, ErrInvalid
	}
	path := "/api/v3/query_sql"
	if c.config.URLParams != "" {
		path += "?" + c.config.URLParams
	}
	r, e := c.read(ctx, "POST", path, body)
	if e != nil {
		return nil, r, e
	}
	rows, e := decodeRows(r.Body)
	return rows, r, e
}
