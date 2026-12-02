package influxdb3

import (
	"bytes"
	"encoding/json"
	"github.com/nyakang/nyadb/internal/db/contract"
	"strings"
)

// Query JSON is an observation,not a complete schema: all-null columns may be
// absent and empty results have no headers. The original receipt preserves this.
func queryProjection(rows []Row) (contract.ResultSet, error) {
	if len(rows) > 10000 {
		return contract.ResultSet{}, ErrBounds
	}
	names := []string{}
	index := map[string]int{}
	for _, row := range rows {
		for _, field := range row {
			if _, ok := index[field.Name]; !ok {
				if len(names) >= 256 {
					return contract.ResultSet{}, ErrBounds
				}
				index[field.Name] = len(names)
				names = append(names, field.Name)
			}
		}
	}
	if len(rows)*len(names) > 1<<20 {
		return contract.ResultSet{}, ErrBounds
	}
	set := contract.ResultSet{Columns: make([]contract.Column, len(names)), Rows: make([][]contract.Cell, len(rows))}
	for i, name := range names {
		set.Columns[i] = contract.Column{Name: name, DatabaseType: "native JSON value", Nullable: true}
	}
	for i, row := range rows {
		cells := make([]contract.Cell, len(names))
		for j := range cells {
			cells[j].Kind = contract.Null
		}
		for _, field := range row {
			raw := bytes.TrimSpace(field.Value)
			if len(raw) > 1<<20 {
				return contract.ResultSet{}, ErrBounds
			}
			cell := contract.Cell{Kind: contract.Null}
			if len(raw) == 0 {
				return contract.ResultSet{}, ErrProtocol
			}
			switch raw[0] {
			case 'n':
				if string(raw) != "null" {
					return contract.ResultSet{}, ErrProtocol
				}
			case '"':
				cell.Kind = contract.Text
				if json.Unmarshal(raw, &cell.Text) != nil {
					return contract.ResultSet{}, ErrProtocol
				}
			case 't', 'f':
				if string(raw) != "true" && string(raw) != "false" {
					return contract.ResultSet{}, ErrProtocol
				}
				cell.Kind = contract.Boolean
				cell.Text = string(raw)
			case '[', '{':
				if !json.Valid(raw) {
					return contract.ResultSet{}, ErrProtocol
				}
				cell.Kind = contract.JSON
				cell.Text = string(raw)
			default:
				var number json.Number
				d := json.NewDecoder(bytes.NewReader(raw))
				d.UseNumber()
				if d.Decode(&number) != nil {
					return contract.ResultSet{}, ErrProtocol
				}
				cell.Kind = contract.Integer
				if strings.ContainsAny(string(raw), ".eE") {
					cell.Kind = contract.Decimal
				}
				cell.Text = string(raw)
			}
			cells[index[field.Name]] = cell
		}
		set.Rows[i] = cells
	}
	return set, nil
}
