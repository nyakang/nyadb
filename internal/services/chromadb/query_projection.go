package chromadb

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// Projection keeps query batches separate and metadata/embeddings as exact
// JSON cells. Unknown fields remain in the complete original receipt.
func recordProjection(request Request, receipt Receipt) ([]contract.ResultSet, error) {
	if request.Method != "POST" {
		return nil, nil
	}
	query := strings.HasSuffix(request.Path, "/query")
	if !query && !strings.HasSuffix(request.Path, "/get") {
		return nil, nil
	}
	var object map[string]json.RawMessage
	if decode(receipt.Body, &object) != nil || object == nil {
		return nil, ErrProtocol
	}
	var batches [][]string
	if query {
		if decode(object["ids"], &batches) != nil || batches == nil {
			return nil, ErrProtocol
		}
	} else {
		var ids []string
		if decode(object["ids"], &ids) != nil || ids == nil {
			return nil, ErrProtocol
		}
		batches = [][]string{ids}
	}
	if len(batches) > 256 {
		return nil, ErrBounds
	}
	type field struct {
		name, label string
		kind        contract.CellKind
		values      [][]json.RawMessage
	}
	fields := []field{{name: "documents", label: "document", kind: contract.Text}, {name: "metadatas", label: "metadata", kind: contract.JSON}, {name: "embeddings", label: "embedding", kind: contract.JSON}, {name: "distances", label: "distance", kind: contract.Decimal}, {name: "uris", label: "uri", kind: contract.Text}, {name: "data", label: "data", kind: contract.JSON}}
	included := []field{}
	for _, f := range fields {
		raw, ok := object[f.name]
		if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			continue
		}
		if query {
			if decode(raw, &f.values) != nil || len(f.values) != len(batches) {
				return nil, ErrProtocol
			}
		} else {
			var values []json.RawMessage
			if decode(raw, &values) != nil || values == nil {
				return nil, ErrProtocol
			}
			f.values = [][]json.RawMessage{values}
		}
		included = append(included, f)
	}
	sets := make([]contract.ResultSet, 0, len(batches))
	total := 0
	for batch, ids := range batches {
		if ids == nil {
			return nil, ErrProtocol
		}
		total += len(ids)
		if total > 10000 {
			return nil, ErrBounds
		}
		columns := []contract.Column{{Name: "id", DatabaseType: "native string"}}
		for _, f := range included {
			if f.values[batch] == nil || len(f.values[batch]) != len(ids) {
				return nil, ErrProtocol
			}
			columns = append(columns, contract.Column{Name: f.label, DatabaseType: string(f.kind), Nullable: true})
		}
		set := contract.ResultSet{Columns: columns, Rows: make([][]contract.Cell, 0, len(ids))}
		seen := map[string]bool{}
		for index, id := range ids {
			if id == "" || seen[id] {
				return nil, ErrProtocol
			}
			seen[id] = true
			row := []contract.Cell{{Kind: contract.Text, Text: id}}
			for _, f := range included {
				raw := bytes.TrimSpace(f.values[batch][index])
				cell := contract.Cell{Kind: f.kind, Text: string(raw)}
				if bytes.Equal(raw, []byte("null")) {
					cell = contract.Cell{Kind: contract.Null}
				} else {
					switch f.kind {
					case contract.Text:
						if decode(raw, &cell.Text) != nil {
							return nil, ErrProtocol
						}
					case contract.Decimal:
						var number json.Number
						if decode(raw, &number) != nil || len(raw) == 0 || raw[0] == '"' {
							return nil, ErrProtocol
						}
					case contract.JSON:
						if len(raw) == 0 || f.name == "metadatas" && raw[0] != '{' || f.name == "embeddings" && raw[0] != '[' {
							return nil, ErrProtocol
						}
					}
				}
				row = append(row, cell)
			}
			set.Rows = append(set.Rows, row)
		}
		sets = append(sets, set)
	}
	return sets, nil
}
