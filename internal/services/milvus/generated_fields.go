package milvus

import "encoding/json"

func collectionAutoID(c Collection) bool {
	var schema struct{ AutoID bool }
	_ = decode(c.Schema, &schema)
	for _, f := range c.Fields {
		if f.PrimaryKey && f.AutoID {
			return true
		}
	}
	return schema.AutoID
}

// Bind the native function to its original input and output fields. Unknown
// function types or conflicting definitions cannot authorize generated writes.
func bm25Outputs(c Collection) (map[string]Field, bool) {
	var schema struct {
		Functions []struct {
			Type                              json.RawMessage
			InputFieldNames, OutputFieldNames []string
		}
	}
	if decode(c.Schema, &schema) != nil {
		return nil, false
	}
	fields := map[string]Field{}
	for _, f := range c.Fields {
		fields[f.Name] = f
	}
	out := map[string]Field{}
	for _, fn := range schema.Functions {
		if string(fn.Type) != "1" && string(fn.Type) != `"BM25"` {
			return nil, false
		}
		if len(fn.InputFieldNames) != 1 || len(fn.OutputFieldNames) != 1 {
			return nil, false
		}
		input, iok := fields[fn.InputFieldNames[0]]
		output, ook := fields[fn.OutputFieldNames[0]]
		if !iok || !ook || input.Type != "VarChar" || input.FunctionOutput || output.Type != "SparseFloatVector" || !output.FunctionOutput || output.PrimaryKey {
			return nil, false
		}
		if _, exists := out[output.Name]; exists {
			return nil, false
		}
		out[output.Name] = input
	}
	for _, f := range c.Fields {
		if f.FunctionOutput {
			if _, ok := out[f.Name]; !ok {
				return nil, false
			}
		}
	}
	return out, true
}

func collectionFunctions(c Collection) json.RawMessage {
	var schema struct{ Functions json.RawMessage }
	_ = decode(c.Schema, &schema)
	return schema.Functions
}
