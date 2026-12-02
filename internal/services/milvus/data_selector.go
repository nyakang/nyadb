package milvus

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type dataSelection struct {
	fields map[string]json.RawMessage
	search bool
	topK   int
}

func uniqueSelectorJSON(d *json.Decoder, depth int) error {
	if depth > 64 {
		return ErrBounds
	}
	token, e := d.Token()
	if e != nil {
		return ErrInvalid
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			token, e := d.Token()
			key, ok := token.(string)
			if e != nil || !ok || seen[key] {
				return ErrInvalid
			}
			seen[key] = true
			if e = uniqueSelectorJSON(d, depth+1); e != nil {
				return e
			}
		}
	case '[':
		for d.More() {
			if e := uniqueSelectorJSON(d, depth+1); e != nil {
				return e
			}
		}
	default:
		return ErrInvalid
	}
	_, e = d.Token()
	return e
}
func parseDataSelection(raw string) (dataSelection, error) {
	result := dataSelection{fields: map[string]json.RawMessage{}, topK: 10}
	if len(raw) > 64<<10 {
		return result, ErrBounds
	}
	if !utf8.ValidString(raw) {
		return result, ErrInvalid
	}
	if strings.TrimSpace(raw) == "" {
		return result, nil
	}
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	decoder.UseNumber()
	if e := uniqueSelectorJSON(decoder, 0); e != nil {
		return result, e
	}
	if _, e := decoder.Token(); e != io.EOF {
		return result, ErrInvalid
	}
	if decode([]byte(raw), &result.fields) != nil || result.fields == nil {
		return result, ErrInvalid
	}
	for key, value := range result.fields {
		switch key {
		case "filter":
			var expression string
			if len(bytes.TrimSpace(value)) == 0 || bytes.TrimSpace(value)[0] != '"' || decode(value, &expression) != nil {
				return result, ErrInvalid
			}
		case "annsField":
			var name string
			if decode(value, &name) != nil || !validName(name) {
				return result, ErrInvalid
			}
		case "data":
			var vectors []json.RawMessage
			if decode(value, &vectors) != nil || len(vectors) != 1 {
				return result, ErrInvalid
			}
			result.search = true
		case "limit":
			if decode(value, &result.topK) != nil || result.topK < 1 || result.topK > 16384 {
				return result, ErrBounds
			}
		case "searchParams":
			var params map[string]json.RawMessage
			if decode(value, &params) != nil || params == nil {
				return result, ErrInvalid
			}
		case "partitionNames":
			var names []string
			if decode(value, &names) != nil || names == nil || len(names) > 128 {
				return result, ErrInvalid
			}
			for _, name := range names {
				if !validName(name) {
					return result, ErrInvalid
				}
			}
		default:
			return result, contract.ErrUnsupported
		}
	}
	if !result.search && (result.fields["annsField"] != nil || result.fields["searchParams"] != nil || result.fields["limit"] != nil) {
		return result, ErrInvalid
	}
	return result, nil
}
func validateDataSelection(raw string) error { _, e := parseDataSelection(raw); return e }
func selectionOptions(o contract.DataOptions) (dataSelection, error) {
	if o.After != nil || o.UseKeyset || o.Condition != nil || len(o.Filters) != 0 || len(o.Sorts) != 0 || o.SortColumn != "" || o.SortDescending {
		return dataSelection{}, contract.ErrUnsupported
	}
	if o.FilterColumn == "" && o.FilterMode == "" && o.FilterValue == "" {
		return parseDataSelection("")
	}
	if o.FilterColumn != "_milvus_request" || o.FilterMode != "milvus_native" {
		return dataSelection{}, contract.ErrUnsupported
	}
	return parseDataSelection(o.FilterValue)
}
func (s dataSelection) request(collection Collection, o contract.DataOptions) (string, map[string]any, error) {
	operation := "entities/query"
	body := map[string]any{"dbName": collection.Database, "collectionName": collection.Name, "filter": "", "limit": o.Limit + 1, "offset": o.Offset, "outputFields": []string{"*"}, "consistencyLevel": "Strong"}
	for key, value := range s.fields {
		if key != "limit" {
			body[key] = json.RawMessage(bytes.Clone(value))
		}
	}
	if s.search {
		operation = "entities/search"
		if o.Offset >= int64(s.topK) {
			return "", nil, ErrBounds
		}
		// REST search ignores top-level offset on the accepted native versions.
		// Fetch the bounded ranked prefix and project this page locally.
		delete(body, "offset")
		body["limit"] = min(int(o.Offset)+o.Limit+1, s.topK)
		var fieldName string
		if raw := s.fields["annsField"]; raw != nil {
			_ = decode(raw, &fieldName)
		}
		if fieldName == "" {
			for _, f := range collection.Fields {
				if strings.HasSuffix(f.Type, "Vector") && !f.FunctionOutput {
					fieldName = f.Name
					break
				}
			}
			if fieldName == "" {
				for _, f := range collection.Fields {
					if strings.HasSuffix(f.Type, "Vector") {
						fieldName = f.Name
						break
					}
				}
			}
		}
		outputs, _ := bm25Outputs(collection)
		found := false
		for _, f := range collection.Fields {
			input, generated := outputs[f.Name]
			if f.Name == fieldName && (supportedVector(f) || generated) {
				var vectors []any
				if decode(s.fields["data"], &vectors) != nil || len(vectors) != 1 {
					return "", nil, ErrInvalid
				}
				var value any
				var e error
				if generated {
					text, ok := vectors[0].(string)
					if !ok || text == "" {
						return "", nil, ErrInvalid
					}
					value, e = writeValue(&input, contract.DataValue{Kind: contract.Text, Text: text})
				} else {
					value, e = vectorInput(f, vectors[0])
				}
				if e != nil {
					return "", nil, e
				}
				body["data"] = []any{value}
				found = true
				break
			}
		}
		if !found {
			return "", nil, contract.ErrUnsupported
		}
		body["annsField"] = fieldName
	}
	return operation, body, nil
}
