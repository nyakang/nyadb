package weaviate

import (
	"encoding/json"
	"github.com/nyakang/nyadb/internal/db/contract"
	"strconv"
	"strings"
)

// The exact original receipt remains available if its grid projection exceeds
// bounds. Projection does not rewrite native returned numbers or field wrappers.
func recordProjection(_ Request, r Receipt) ([]contract.ResultSet, error) {
	if len(r.Body) == 0 {
		return nil, nil
	}
	p, e := Project(r)
	if e != nil {
		return nil, e
	}
	if len(p.Rows) > 10000 || len(p.Columns) > 256 || len(p.Rows)*len(p.Columns) > 1<<20 {
		return nil, ErrBounds
	}
	set := contract.ResultSet{Columns: make([]contract.Column, len(p.Columns)), Rows: make([][]contract.Cell, len(p.Rows))}
	for i, k := range p.Columns {
		set.Columns[i] = contract.Column{Name: k, DatabaseType: "native JSON value", Nullable: true}
	}
	for i, row := range p.Rows {
		set.Rows[i] = make([]contract.Cell, len(row))
		for j, value := range row {
			cell := contract.Cell{Kind: contract.Null}
			switch v := value.(type) {
			case nil:
			case string:
				cell = contract.Cell{Kind: contract.Text, Text: v}
			case bool:
				cell = contract.Cell{Kind: contract.Boolean, Text: strconv.FormatBool(v)}
			case json.Number:
				cell = contract.Cell{Kind: contract.Integer, Text: string(v)}
				if strings.ContainsAny(string(v), ".eE") {
					cell.Kind = contract.Decimal
				}
			default:
				raw, e := json.Marshal(v)
				if e != nil {
					return nil, ErrProtocol
				}
				cell = contract.Cell{Kind: contract.JSON, Text: string(raw)}
			}
			if len(cell.Text) > 1<<20 {
				return nil, ErrBounds
			}
			set.Rows[i][j] = cell
		}
	}
	return []contract.ResultSet{set}, nil
}
