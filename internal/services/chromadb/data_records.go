package chromadb

import (
	"bytes"
	"encoding/json"
	"net/url"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func pathPart(s string) string { return url.PathEscape(s) }

var dataNames = []string{"id", "document", "metadata", "embedding", "uri"}

func dataColumns() []contract.StructureColumn {
	return []contract.StructureColumn{
		{Name: "id", Type: "native string", DataType: "text", ValueKind: contract.Text, Position: 1, Generated: true},
		{Name: "document", Type: "native document", DataType: "text", ValueKind: contract.Text, Position: 2, Generated: true},
		{Name: "metadata", Type: "native metadata JSON", DataType: "json", ValueKind: contract.JSON, Position: 3, Generated: true},
		{Name: "embedding", Type: "native vector JSON", DataType: "json", ValueKind: contract.JSON, Position: 4, Generated: true},
		{Name: "uri", Type: "native URI", DataType: "text", ValueKind: contract.Text, Position: 5, Generated: true},
	}
}

type dataRecord struct{ values []contract.Cell }

func parseDataRecords(raw []byte, limit int) ([]dataRecord, error) {
	var object map[string]json.RawMessage
	if decode(raw, &object) != nil || object == nil {
		return nil, ErrProtocol
	}
	var ids []string
	if decode(object["ids"], &ids) != nil || ids == nil || len(ids) > limit {
		return nil, ErrProtocol
	}
	fields := []struct {
		name string
		kind contract.CellKind
	}{{"documents", contract.Text}, {"metadatas", contract.JSON}, {"embeddings", contract.JSON}, {"uris", contract.Text}}
	arrays := make([][]json.RawMessage, len(fields))
	for i, f := range fields {
		value, ok := object[f.name]
		if !ok {
			return nil, ErrProtocol
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			continue
		}
		if decode(value, &arrays[i]) != nil || arrays[i] == nil || len(arrays[i]) != len(ids) {
			return nil, ErrProtocol
		}
	}
	records := make([]dataRecord, 0, len(ids))
	seen := map[string]bool{}
	for row, id := range ids {
		if id == "" || len(id) > 4096 || !utf8.ValidString(id) || seen[id] {
			return nil, ErrProtocol
		}
		seen[id] = true
		values := []contract.Cell{{Kind: contract.Text, Text: id}}
		for column, f := range fields {
			cell := contract.Cell{Kind: contract.Null}
			if arrays[column] != nil {
				raw := bytes.TrimSpace(arrays[column][row])
				if !bytes.Equal(raw, []byte("null")) {
					cell.Kind, cell.Text = f.kind, string(raw)
					if f.kind == contract.Text {
						if decode(raw, &cell.Text) != nil {
							return nil, ErrProtocol
						}
					} else if f.name == "metadatas" {
						if len(raw) == 0 || raw[0] != '{' {
							return nil, ErrProtocol
						}
					} else {
						var numbers []json.Number
						if decode(raw, &numbers) != nil || numbers == nil || len(numbers) == 0 {
							return nil, ErrProtocol
						}
						for _, n := range numbers {
							if n == "" {
								return nil, ErrProtocol
							}
						}
					}
				}
			}
			values = append(values, cell)
		}
		records = append(records, dataRecord{values: values})
	}
	return records, nil
}
func dataInclude() []string { return []string{"documents", "metadatas", "embeddings", "uris"} }
