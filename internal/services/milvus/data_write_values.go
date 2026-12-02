package milvus

import (
	"encoding/json"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// Native entity editing binds accepted scalar and generated schema modes.
// Each supported vector has separate observed and input representations.
func writableCollection(c Collection) bool {
	outputs, valid := bm25Outputs(c)
	if !valid {
		return false
	}
	for _, f := range c.Fields {
		if f.FunctionOutput {
			if _, ok := outputs[f.Name]; !ok {
				return false
			}
			continue
		}
		if f.AutoID && !f.PrimaryKey {
			return false
		}
		switch f.Type {
		case "Bool", "Int8", "Int16", "Int32", "Int64", "Float", "Double", "JSON", "Geometry":
		case "Array":
			if _, _, ok := arrayElement(f); !ok {
				return false
			}
		case "VarChar":
			if n, ok := writeFieldLimit(f, "max_length"); !ok || n == 0 {
				return false
			}
		case "FloatVector", "Float16Vector", "BFloat16Vector", "BinaryVector", "Int8Vector", "SparseFloatVector":
			if !supportedVector(f) {
				return false
			}
		default:
			return false
		}
	}
	return len(c.Fields) > 0
}

func collectionDynamicFields(c Collection) bool {
	var schema struct{ EnableDynamicField bool }
	return decode(c.Schema, &schema) == nil && schema.EnableDynamicField
}

func writeFieldLimit(f Field, key string) (uint64, bool) {
	var field map[string]json.RawMessage
	if decode(f.Native, &field) != nil {
		return 0, false
	}
	var params map[string]json.RawMessage
	if decode(field["elementTypeParams"], &params) == nil {
		if value := params[key]; value != nil {
			n, e := unsigned(value, 32)
			return n, e == nil
		}
	}
	var pairs []struct {
		Key   string
		Value json.RawMessage
	}
	if decode(field["params"], &pairs) != nil {
		return 0, false
	}
	for _, p := range pairs {
		if p.Key == key {
			n, e := unsigned(p.Value, 32)
			return n, e == nil
		}
	}
	return 0, false
}

func strictWriteJSON(raw string, out any) error {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if e := uniqueSelectorJSON(decoder, 0); e != nil {
		return e
	}
	if _, e := decoder.Token(); e != io.EOF {
		return ErrInvalid
	}
	return decode([]byte(raw), out)
}
func finiteWriteJSON(value any) bool {
	switch v := value.(type) {
	case json.Number:
		n, e := v.Float64()
		return e == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
	case []any:
		for _, item := range v {
			if !finiteWriteJSON(item) {
				return false
			}
		}
	case map[string]any:
		for _, item := range v {
			if !finiteWriteJSON(item) {
				return false
			}
		}
	}
	return true
}

func writeNumber(text string) (json.Number, error) {
	var v any
	if decode([]byte(text), &v) != nil {
		return "", ErrInvalid
	}
	n, ok := v.(json.Number)
	if !ok {
		return "", ErrInvalid
	}
	return n, nil
}
func writeValue(f *Field, v contract.DataValue) (any, error) {
	if v.Binary || len(v.Bytes) != 0 || v.Default || !utf8.ValidString(v.Text) {
		return nil, ErrInvalid
	}
	if v.Null || v.Kind == contract.Null {
		if f != nil && (!f.Nullable || f.PrimaryKey) {
			return nil, ErrInvalid
		}
		return nil, nil
	}
	kind := "dynamic"
	if f != nil {
		kind = f.Type
	}
	switch kind {
	case "Geometry":
		// WKT is native text, not a SQL spatial expression or JSON value.
		// The original server validates its geometry grammar; a native error
		// retains the original write receipt and must never cause a replay.
		if v.Kind != "" && v.Kind != contract.Text || strings.TrimSpace(v.Text) == "" || strings.ContainsRune(v.Text, 0) {
			return nil, ErrInvalid
		}
		return v.Text, nil
	case "Array":
		var value any
		if strictWriteJSON(v.Text, &value) != nil {
			return nil, ErrInvalid
		}
		return arrayInput(*f, value)
	case "VarChar":
		limit, ok := writeFieldLimit(*f, "max_length")
		if !ok || limit == 0 {
			return nil, contract.ErrUnsupported
		}
		if uint64(len(v.Text)) > limit {
			return nil, ErrBounds
		}
		return v.Text, nil
	case "Bool":
		if v.Text == "true" {
			return true, nil
		}
		if v.Text == "false" {
			return false, nil
		}
		return nil, ErrInvalid
	case "Int8", "Int16", "Int32", "Int64":
		bits, _ := strconv.Atoi(strings.TrimPrefix(kind, "Int"))
		n, e := strconv.ParseInt(v.Text, 10, bits)
		if e != nil {
			return nil, ErrInvalid
		}
		return json.Number(strconv.FormatInt(n, 10)), nil
	case "Float", "Double":
		n, e := writeNumber(v.Text)
		if e != nil {
			return nil, e
		}
		x, e := n.Float64()
		if e != nil || math.IsInf(x, 0) || math.IsNaN(x) || kind == "Float" && math.Abs(x) > math.MaxFloat32 {
			return nil, ErrInvalid
		}
		return n, nil
	case "FloatVector", "Float16Vector", "BFloat16Vector", "BinaryVector", "Int8Vector", "SparseFloatVector":
		var value any
		if strictWriteJSON(v.Text, &value) != nil {
			return nil, ErrInvalid
		}
		return vectorInput(*f, value)
	case "JSON":
		var value any
		if strictWriteJSON(v.Text, &value) != nil || !finiteWriteJSON(value) || value == nil && f != nil && !f.Nullable {
			return nil, ErrInvalid
		}
		return value, nil
	case "dynamic":
		switch v.Kind {
		case "", contract.Text:
			return v.Text, nil
		case contract.Boolean:
			return writeValue(&Field{Type: "Bool"}, v)
		case contract.Integer, contract.Decimal, contract.Floating:
			number, e := writeNumber(v.Text)
			if e != nil || !finiteWriteJSON(number) {
				return nil, ErrInvalid
			}
			return number, nil
		case contract.JSON:
			return writeValue(&Field{Type: "JSON"}, v)
		default:
			return nil, contract.ErrUnsupported
		}
	default:
		return nil, contract.ErrUnsupported
	}
}

func completeWriteEntity(c Collection, original json.RawMessage, edit contract.DataEdit) (map[string]any, error) {
	if !writableCollection(c) || edit.GraphEndpoints != nil || len(edit.Values) == 0 {
		return nil, contract.ErrUnsupported
	}
	entity := map[string]any{}
	if original != nil && decode(original, &entity) != nil {
		return nil, ErrProtocol
	}
	// Declared JSON fields arrive as JSON text in a native string. Decode only
	// those schema fields; dynamic strings remain ordinary strings.
	if original != nil {
		for _, field := range c.Fields {
			if field.Type == "Geometry" && entity[field.Name] != nil {
				value, e := geometryObservationInput(entity[field.Name])
				if e != nil {
					return nil, e
				}
				entity[field.Name] = value
			}
			if field.FunctionOutput {
				delete(entity, field.Name)
				continue
			}
			if field.Type == "Array" && entity[field.Name] != nil {
				value, e := arrayObservationInput(field, entity[field.Name])
				if e != nil {
					return nil, e
				}
				entity[field.Name] = value
			}
			if supportedVector(field) && entity[field.Name] != nil {
				value, e := vectorObservationInput(field, entity[field.Name])
				if e != nil {
					return nil, e
				}
				entity[field.Name] = value
			}
			if field.Type != "JSON" {
				continue
			}
			if text, ok := entity[field.Name].(string); ok {
				var value any
				if strictWriteJSON(text, &value) != nil || !finiteWriteJSON(value) || value == nil && !field.Nullable {
					return nil, contract.ErrUnsupported
				}
				entity[field.Name] = value
			}
		}
	}
	fields := map[string]Field{}
	key := ""
	for _, f := range c.Fields {
		fields[f.Name] = f
		if f.PrimaryKey {
			key = f.Name
		}
	}
	for name, v := range edit.Values {
		if !validName(name) {
			return nil, ErrInvalid
		}
		var field *Field
		if f, ok := fields[name]; ok {
			field = &f
		}
		if field != nil && (field.FunctionOutput || field.PrimaryKey && collectionAutoID(c)) {
			return nil, contract.ErrUnsupported
		}
		if field == nil && !collectionDynamicFields(c) {
			return nil, contract.ErrUnsupported
		}
		if v.Default {
			if v.Null || v.Binary || v.Text != "" || len(v.Bytes) != 0 {
				return nil, ErrInvalid
			}
			if field == nil || field.PrimaryKey || !field.HasDefault && !field.Nullable {
				return nil, contract.ErrUnsupported
			}
			delete(entity, name)
			continue
		}
		value, e := writeValue(field, v)
		if e != nil {
			return nil, e
		}
		if edit.Original != nil && name == key && entity[name] != value {
			return nil, contract.ErrDataConflict
		}
		entity[name] = value
	}
	for _, f := range c.Fields {
		if f.FunctionOutput || f.PrimaryKey && collectionAutoID(c) && original == nil {
			continue
		}
		if _, ok := entity[f.Name]; !ok && (f.PrimaryKey || !f.Nullable && !f.HasDefault) {
			return nil, ErrInvalid
		}
	}
	raw, e := json.Marshal(entity)
	if e != nil || len(raw) > contract.DataEditMaxBytes {
		return nil, contract.ErrDataEditLimit
	}
	return entity, nil
}
