package weaviate

import (
	"bytes"
	"encoding/json"

	"github.com/nyakang/nyadb/internal/db/contract"
)

var dataNames = []string{"id", "class", "properties", "vector", "vectors", "creationTimeUnix", "lastUpdateTimeUnix", "tenant"}
var dataKinds = []contract.CellKind{contract.Text, contract.Text, contract.JSON, contract.JSON, contract.JSON, contract.Integer, contract.Integer, contract.Text}

type dataRecord struct{ values []contract.Cell }

func dataColumns() []contract.StructureColumn {
	out := make([]contract.StructureColumn, len(dataNames))
	for i, name := range dataNames {
		out[i] = contract.StructureColumn{Name: name, Type: "native " + string(dataKinds[i]), DataType: string(dataKinds[i]), ValueKind: dataKinds[i], Position: int64(i + 1), Generated: true}
	}
	return out
}
func nativeUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func parseDataRecord(raw []byte, class string) (dataRecord, error) {
	var o map[string]json.RawMessage
	if decode(raw, &o) != nil || o == nil {
		return dataRecord{}, ErrProtocol
	}
	record := dataRecord{values: make([]contract.Cell, len(dataNames))}
	for i, name := range dataNames {
		v := bytes.TrimSpace(o[name])
		cell := contract.Cell{Kind: contract.Null}
		if len(v) > 0 && !bytes.Equal(v, []byte("null")) {
			cell.Kind = dataKinds[i]
			switch cell.Kind {
			case contract.Text:
				if decode(v, &cell.Text) != nil {
					return record, ErrProtocol
				}
			case contract.Integer:
				var n json.Number
				if decode(v, &n) != nil || len(v) == 0 || v[0] == '"' {
					return record, ErrProtocol
				}
				value, e := n.Int64()
				if e != nil || value < 0 {
					return record, ErrProtocol
				}
				cell.Text = string(n)
			default:
				if (name == "properties" || name == "vectors") && v[0] != '{' || name == "vector" && v[0] != '[' {
					return record, ErrProtocol
				}
				var exact any
				if decode(v, &exact) != nil {
					return record, ErrProtocol
				}
				canonical, e := json.Marshal(exact)
				if e != nil {
					return record, ErrProtocol
				}
				cell.Text = string(canonical)
			}
		}
		record.values[i] = cell
	}
	if !nativeUUID(record.values[0].Text) || record.values[1].Text != class || record.values[5].Kind != contract.Integer || record.values[6].Kind != contract.Integer || record.values[7].Text != "" {
		return record, ErrProtocol
	}
	return record, nil
}
func parseDataRecords(raw []byte, class string, limit int) ([]dataRecord, error) {
	var o map[string]json.RawMessage
	if decode(raw, &o) != nil || o == nil {
		return nil, ErrProtocol
	}
	var rows []json.RawMessage
	if decode(o["objects"], &rows) != nil || rows == nil || len(rows) > limit {
		return nil, ErrProtocol
	}
	out := make([]dataRecord, 0, len(rows))
	seen := map[string]bool{}
	for _, raw := range rows {
		r, e := parseDataRecord(raw, class)
		if e != nil {
			return nil, e
		}
		if seen[r.values[0].Text] {
			return nil, ErrProtocol
		}
		seen[r.values[0].Text] = true
		out = append(out, r)
	}
	return out, nil
}
