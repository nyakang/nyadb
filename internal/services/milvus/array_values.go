package milvus

import (
	"encoding/json"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// The native Array observation is a protobuf JSON wrapper, not write input.
// Interpret it only for declared Array fields, never for dynamic JSON objects.
func arrayElement(f Field) (Field, string, bool) {
	var raw map[string]json.RawMessage
	if f.Type != "Array" || decode(f.Native, &raw) != nil {
		return Field{}, "", false
	}
	kind := fieldString(raw, "elementType")
	if kind == "" {
		n, e := unsigned(raw["elementType"], 32)
		if e != nil {
			return Field{}, "", false
		}
		kind = map[uint64]string{1: "Bool", 2: "Int8", 3: "Int16", 4: "Int32", 5: "Int64", 10: "Float", 11: "Double", 21: "VarChar"}[n]
	}
	wrapper := map[string]string{"Bool": "BoolData", "Int8": "IntData", "Int16": "IntData", "Int32": "IntData", "Int64": "LongData", "Float": "FloatData", "Double": "DoubleData", "VarChar": "StringData"}[kind]
	capacity, ok := writeFieldLimit(f, "max_capacity")
	if wrapper == "" || !ok || capacity == 0 || capacity > 4096 {
		return Field{}, "", false
	}
	if kind == "VarChar" {
		n, ok := writeFieldLimit(f, "max_length")
		if !ok || n == 0 {
			return Field{}, "", false
		}
	}
	return Field{Type: kind, Native: f.Native}, wrapper, true
}
func arrayInput(f Field, value any) (any, error) {
	element, _, ok := arrayElement(f)
	if !ok {
		return nil, contract.ErrUnsupported
	}
	values, ok := value.([]any)
	if !ok || values == nil {
		return nil, ErrInvalid
	}
	capacity, _ := writeFieldLimit(f, "max_capacity")
	if uint64(len(values)) > capacity {
		return nil, ErrBounds
	}
	out := make([]any, len(values))
	for i, v := range values {
		if v == nil {
			return nil, ErrInvalid
		}
		switch element.Type {
		case "VarChar":
			if _, ok := v.(string); !ok {
				return nil, ErrInvalid
			}
		case "Bool":
			if _, ok := v.(bool); !ok {
				return nil, ErrInvalid
			}
		default:
			if _, ok := v.(json.Number); !ok {
				return nil, ErrInvalid
			}
		}
		cell, e := dataCell(v)
		if e != nil {
			return nil, e
		}
		out[i], e = writeValue(&element, contract.DataValue{Kind: cell.Kind, Text: cell.Text})
		if e != nil {
			return nil, e
		}
	}
	return out, nil
}
func arrayObservationInput(f Field, value any) (any, error) {
	_, wrapper, ok := arrayElement(f)
	if !ok {
		return nil, contract.ErrUnsupported
	}
	// Some server versions can return the direct array representation.
	if _, ok := value.([]any); ok {
		return arrayInput(f, value)
	}
	outer, ok := value.(map[string]any)
	if !ok || len(outer) != 1 {
		return nil, ErrProtocol
	}
	// Both accepted native versions encode an empty Array as {"Data":null}.
	if raw, present := outer["Data"]; present && raw == nil {
		return []any{}, nil
	}
	data, ok := outer["Data"].(map[string]any)
	if !ok || len(data) != 1 {
		return nil, ErrProtocol
	}
	typed, ok := data[wrapper].(map[string]any)
	if !ok || len(typed) > 1 {
		return nil, ErrProtocol
	}
	values, present := typed["data"]
	if len(typed) == 1 && !present {
		return nil, ErrProtocol
	}
	if values == nil {
		values = []any{}
	}
	return arrayInput(f, values)
}
func arrayCell(f Field, value any) (contract.Cell, error) {
	input, e := arrayObservationInput(f, value)
	if e != nil {
		return contract.Cell{}, e
	}
	return dataCell(input)
}
