package milvus

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
)

// DatabaseList distinguishes observed namespaces from a compatibility fallback.
// A fallback never establishes namespace existence, absence, or write identity.
type DatabaseList struct {
	Names    []string
	Complete bool
}

func (c *Client) native(ctx context.Context, operation string, value any) (Receipt, error) {
	body, err := json.Marshal(value)
	if err != nil {
		return Receipt{}, ErrInvalid
	}
	return c.Do(ctx, Request{Method: "POST", Path: "/v2/vectordb/" + operation, Body: body})
}

func nativeNames(raw []byte, aliases ...string) ([]string, error) {
	var values []json.RawMessage
	if decode(raw, &values) != nil || values == nil {
		return nil, ErrProtocol
	}
	if len(values) > 4096 {
		return nil, ErrBounds
	}
	seen := map[string]bool{}
	for _, raw := range values {
		var name string
		if decode(raw, &name) != nil {
			var item map[string]json.RawMessage
			if decode(raw, &item) != nil {
				return nil, ErrProtocol
			}
			for _, key := range aliases {
				if decode(item[key], &name) == nil {
					break
				}
			}
		}
		if !validName(name) {
			return nil, ErrProtocol
		}
		seen[name] = true
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func (c *Client) Databases(ctx context.Context) (DatabaseList, Receipt, error) {
	fallback := DatabaseList{Names: []string{c.config.Database}}
	r, err := c.native(ctx, "databases/list", map[string]any{})
	if err != nil {
		return fallback, r, err
	}
	body, err := envelope(r.Body)
	if err != nil {
		return fallback, r, err
	}
	names, err := nativeNames(body["data"], "dbName", "name")
	if err != nil {
		return fallback, r, err
	}
	return DatabaseList{Names: names, Complete: true}, r, nil
}

func (c *Client) Collections(ctx context.Context, database string) ([]string, Receipt, error) {
	if database == "" {
		database = "default"
	}
	if !validName(database) {
		return nil, Receipt{}, ErrInvalid
	}
	r, err := c.native(ctx, "collections/list", map[string]any{"dbName": database})
	if err != nil {
		return nil, r, err
	}
	body, err := envelope(r.Body)
	if err != nil {
		return nil, r, err
	}
	names, err := nativeNames(body["data"], "collectionName", "name")
	return names, r, err
}

// Collection keeps the qualified native incarnation and the entire native
// definition. Schema is an observation, not a compare-and-swap transaction.
type Collection struct {
	Database, Name, NativeID string
	Fields                   []Field
	Schema                   json.RawMessage
}
type Field struct {
	Name, Type                                               string
	Dimension                                                uint32
	PrimaryKey, AutoID, Nullable, HasDefault, FunctionOutput bool
	Native                                                   json.RawMessage
}

func fieldString(v map[string]json.RawMessage, names ...string) string {
	for _, name := range names {
		var out string
		if decode(v[name], &out) == nil {
			return out
		}
	}
	return ""
}
func fieldBool(v map[string]json.RawMessage, names ...string) bool {
	for _, name := range names {
		var out bool
		if decode(v[name], &out) == nil {
			return out
		}
	}
	return false
}
func unsigned(raw []byte, bits int) (uint64, error) {
	var n json.Number
	if decode(raw, &n) == nil {
		return strconv.ParseUint(n.String(), 10, bits)
	}
	var text string
	if decode(raw, &text) != nil {
		return 0, ErrProtocol
	}
	return strconv.ParseUint(text, 10, bits)
}

func parseField(raw json.RawMessage) (Field, error) {
	var v map[string]json.RawMessage
	if decode(raw, &v) != nil || v == nil {
		return Field{}, ErrProtocol
	}
	f := Field{Name: fieldString(v, "fieldName", "name"), Type: fieldString(v, "dataType", "type"), PrimaryKey: fieldBool(v, "primaryKey", "isPrimaryKey", "is_primary_key"), AutoID: fieldBool(v, "autoId", "auto_id"), Nullable: fieldBool(v, "nullable"), FunctionOutput: fieldBool(v, "isFunctionOutput", "is_function_output"), Native: append(json.RawMessage(nil), raw...)}
	if !validName(f.Name) {
		return f, ErrProtocol
	}
	if f.Type == "" {
		n, err := unsigned(v["type"], 32)
		if err != nil {
			return f, ErrProtocol
		}
		f.Type = map[uint64]string{1: "Bool", 2: "Int8", 3: "Int16", 4: "Int32", 5: "Int64", 10: "Float", 11: "Double", 20: "String", 21: "VarChar", 22: "Array", 23: "JSON", 24: "Geometry", 100: "BinaryVector", 101: "FloatVector", 102: "Float16Vector", 103: "BFloat16Vector", 104: "SparseFloatVector", 105: "Int8Vector"}[n]
		if f.Type == "" {
			f.Type = "native:" + strconv.FormatUint(n, 10)
		}
	}
	if value := v["defaultValue"]; value != nil {
		var d any
		if decode(value, &d) != nil {
			return f, ErrProtocol
		}
		f.HasDefault = d != nil
	}
	var params map[string]json.RawMessage
	var dim json.RawMessage
	if decode(v["elementTypeParams"], &params) == nil {
		dim = params["dim"]
	}
	if dim == nil {
		var pairs []struct {
			Key   string
			Value json.RawMessage
		}
		if decode(v["params"], &pairs) == nil {
			for _, p := range pairs {
				if p.Key == "dim" {
					dim = p.Value
					break
				}
			}
		}
	}
	if dim != nil {
		n, err := unsigned(dim, 32)
		if err != nil || n == 0 {
			return f, ErrProtocol
		}
		f.Dimension = uint32(n)
	}
	return f, nil
}

func (c *Client) Collection(ctx context.Context, database, name string) (Collection, Receipt, error) {
	if database == "" {
		database = "default"
	}
	if !validName(database) || !validName(name) {
		return Collection{}, Receipt{}, ErrInvalid
	}
	r, err := c.native(ctx, "collections/describe", map[string]any{"dbName": database, "collectionName": name})
	if err != nil {
		return Collection{}, r, err
	}
	body, err := envelope(r.Body)
	if err != nil {
		return Collection{}, r, err
	}
	var v struct {
		CollectionName string
		CollectionID   json.RawMessage
		Fields         []json.RawMessage
	}
	if decode(body["data"], &v) != nil || v.CollectionName != name || v.Fields == nil {
		return Collection{}, r, ErrProtocol
	}
	id, err := unsigned(v.CollectionID, 64)
	if err != nil || id == 0 {
		return Collection{}, r, ErrProtocol
	}
	result := Collection{Database: database, Name: name, NativeID: strconv.FormatUint(id, 10), Schema: append(json.RawMessage(nil), body["data"]...)}
	seen := map[string]bool{}
	for _, raw := range v.Fields {
		field, err := parseField(raw)
		if err != nil || seen[field.Name] {
			return Collection{}, r, ErrProtocol
		}
		seen[field.Name] = true
		result.Fields = append(result.Fields, field)
	}
	return result, r, nil
}
