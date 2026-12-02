package milvus

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"sort"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type dataRecord struct {
	raw    json.RawMessage
	values []contract.Cell
	id     contract.Cell
	digest string
}

func dataCell(value any) (contract.Cell, error) {
	switch v := value.(type) {
	case nil:
		return contract.Cell{Kind: contract.Null}, nil
	case string:
		return contract.Cell{Kind: contract.Text, Text: v}, nil
	case bool:
		if v {
			return contract.Cell{Kind: contract.Boolean, Text: "true"}, nil
		}
		return contract.Cell{Kind: contract.Boolean, Text: "false"}, nil
	case json.Number:
		kind := contract.Integer
		if strings.ContainsAny(string(v), ".eE") {
			kind = contract.Decimal
		}
		return contract.Cell{Kind: kind, Text: string(v)}, nil
	default:
		raw, e := json.Marshal(v)
		if e != nil {
			return contract.Cell{}, ErrProtocol
		}
		return contract.Cell{Kind: contract.JSON, Text: string(raw)}, nil
	}
}
func dataColumns(collection Collection, names []string) []contract.StructureColumn {
	out := make([]contract.StructureColumn, len(names))
	for i, name := range names {
		out[i] = contract.StructureColumn{Name: name, Type: "dynamic", DataType: "dynamic", Position: int64(i + 1)}
		for _, f := range collection.Fields {
			if f.Name == name {
				out[i].Type = f.Type
				out[i].DataType = f.Type
				if f.Type == "Geometry" {
					out[i].ValueKind = contract.Text
				}
				if f.Type == "JSON" || f.Type == "Array" || supportedVector(f) {
					out[i].ValueKind = contract.JSON
				}
				out[i].Nullable = f.Nullable
				out[i].Generated = f.AutoID || f.FunctionOutput || f.PrimaryKey && collectionAutoID(collection)
				out[i].Extra = string(f.Native)
				if f.HasDefault {
					var raw map[string]json.RawMessage
					_ = decode(f.Native, &raw)
					value := string(raw["defaultValue"])
					out[i].Default = &value
				}
				if f.PrimaryKey {
					out[i].Key = "PRI"
				}
				break
			}
		}
	}
	return out
}
func parseDataRecords(raw []byte, collection Collection, names []string, limit int) ([]dataRecord, []string, error) {
	body, e := envelope(raw)
	if e != nil {
		return nil, nil, e
	}
	var rows []map[string]any
	if decode(body["data"], &rows) != nil || rows == nil || len(rows) > limit {
		return nil, nil, ErrProtocol
	}
	key, kind := "", contract.Integer
	fields := map[string]Field{}
	for _, f := range collection.Fields {
		fields[f.Name] = f
		if f.PrimaryKey {
			key = f.Name
			if f.Type == "VarChar" {
				kind = contract.Text
			}
		}
	}
	if key == "" {
		return nil, nil, ErrProtocol
	}
	if names == nil {
		seen := map[string]bool{}
		for _, f := range collection.Fields {
			seen[f.Name] = true
			if f.FunctionOutput {
				continue
			}
			names = append(names, f.Name)
			seen[f.Name] = true
		}
		extra := []string{}
		for _, row := range rows {
			for name := range row {
				if !seen[name] {
					seen[name] = true
					extra = append(extra, name)
				}
			}
		}
		sort.Strings(extra)
		names = append(names, extra...)
	}
	if len(names) > 4096 {
		return nil, nil, ErrBounds
	}
	records := make([]dataRecord, len(rows))
	seen := map[string]bool{}
	for i, row := range rows {
		if row == nil {
			return nil, nil, ErrProtocol
		}
		id, e := dataCell(row[key])
		if e != nil || id.Kind != kind {
			return nil, nil, ErrProtocol
		}
		if kind == contract.Integer {
			if _, e := json.Number(id.Text).Int64(); e != nil {
				return nil, nil, ErrProtocol
			}
		}
		if seen[id.Text] {
			return nil, nil, ErrProtocol
		}
		seen[id.Text] = true
		canonical, e := json.Marshal(row)
		if e != nil {
			return nil, nil, ErrProtocol
		}
		digest := sha256.Sum256(canonical)
		record := dataRecord{raw: canonical, id: id, digest: hex.EncodeToString(digest[:]), values: make([]contract.Cell, len(names))}
		for j, name := range names {
			v, e := dataCell(row[name])
			if fields[name].Type == "Geometry" && row[name] != nil {
				v, e = geometryCell(row[name])
			}
			if fields[name].Type == "Array" && row[name] != nil {
				v, e = arrayCell(fields[name], row[name])
			}
			if supportedVector(fields[name]) && row[name] != nil {
				v, e = vectorCell(fields[name], row[name])
			}
			if fields[name].Type == "JSON" {
				if text, ok := row[name].(string); ok {
					if !json.Valid([]byte(text)) {
						return nil, nil, ErrProtocol
					}
					v = contract.Cell{Kind: contract.JSON, Text: text}
				}
			}

			if e != nil {
				return nil, nil, e
			}
			record.values[j] = v
		}
		records[i] = record
	}
	return records, slices.Clone(names), nil
}
