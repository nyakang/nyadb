package influxdb

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func validateDataReadOptions(o contract.DataOptions) error {
	if o.After != nil || o.UseKeyset || o.Condition != nil || len(o.Filters) > 0 || o.FilterColumn != "" || o.FilterValue != "" || o.FilterMode != "" || len(o.Sorts) > 1 {
		return contract.ErrUnsupported
	}
	if o.SortColumn != "" && o.SortColumn != "time" || o.SortColumn == "" && o.SortDescending {
		return contract.ErrUnsupported
	}
	if len(o.Sorts) > 0 && (o.SortColumn != "" || o.Sorts[0].Column != "time") {
		return contract.ErrUnsupported
	}
	return nil
}
func dataOrder(o contract.DataOptions) string {
	if len(o.Sorts) == 1 {
		if o.Sorts[0].Descending {
			return "DESC"
		}
		return "ASC"
	}
	if o.SortColumn == "time" && !o.SortDescending {
		return "ASC"
	}
	return "DESC"
}

type dataPlan struct {
	columns                   []contract.StructureColumn
	expressions, candidates   []string
	aliases, candidateAliases []string
	tags, candidateTags       []int
	mixed                     bool
}

// All result aliases are generated and validated. Display names retain native
// field names, with explicit tag disambiguation when a field has the same name.
// Cast projections discover row identities only; they are never displayed as
// the original point's values.
func planData(columns []Column) (*dataPlan, error) {
	p := &dataPlan{columns: []contract.StructureColumn{{Name: "time", Type: "timestamp (ns)", DataType: "timestamp", ValueKind: contract.DateTime, Position: 1, Extra: "influxdb:time"}}, aliases: []string{"time"}, candidateAliases: []string{"time"}}
	used := map[string]bool{"time": true}
	for _, col := range columns {
		used[col.Name] = true
	}
	fields := 0
	add := func(col Column, role string) {
		name := col.Name
		if role == "tag" && col.Role == "ambiguous" {
			name = col.Name + " [tag]"
			for n := 2; used[name]; n++ {
				name = fmt.Sprintf("%s [tag %d]", col.Name, n)
			}
		}
		used[name] = true
		kind := contract.Text
		dataType := "string"
		if role == "field" {
			dataType = strings.Join(col.FieldTypes, " / ")
			if len(col.FieldTypes) == 1 {
				switch col.FieldTypes[0] {
				case "integer", "unsigned":
					kind = contract.Integer
				case "float":
					kind = contract.Floating
				case "boolean":
					kind = contract.Boolean
				}
			}
		}
		alias := fmt.Sprintf("_nyadb_c%d", len(p.columns))
		p.expressions = append(p.expressions, quoteIdentifier(col.Name)+"::"+role+" AS "+quoteIdentifier(alias))
		p.aliases = append(p.aliases, alias)
		p.columns = append(p.columns, contract.StructureColumn{Name: name, Type: dataType, DataType: dataType, ValueKind: kind, Nullable: true, Position: int64(len(p.columns) + 1), Extra: "influxdb:" + role, Comment: col.Name})
		if role == "tag" {
			p.tags = append(p.tags, len(p.columns)-1)
			p.candidateTags = append(p.candidateTags, len(p.candidateAliases))
			p.candidates = append(p.candidates, quoteIdentifier(col.Name)+"::tag AS "+quoteIdentifier(alias))
			p.candidateAliases = append(p.candidateAliases, alias)
		} else {
			for i, typ := range col.FieldTypes {
				alias := fmt.Sprintf("_nyadb_f%d_%d", len(p.columns)-1, i)
				p.candidates = append(p.candidates, quoteIdentifier(col.Name)+"::"+typ+" AS "+quoteIdentifier(alias))
				p.candidateAliases = append(p.candidateAliases, alias)
			}
		}
	}
	for _, col := range columns {
		if col.Role == "time" && col.Name == "time" {
			continue
		}
		if col.Name == "time" || col.Role != "field" && col.Role != "tag" && col.Role != "ambiguous" {
			return nil, contract.ErrUnsupported
		}
		if col.Role != "tag" {
			if len(col.FieldTypes) == 0 {
				return nil, ErrProtocol
			}
			for _, typ := range col.FieldTypes {
				if !slices.Contains([]string{"integer", "unsigned", "float", "boolean", "string"}, typ) {
					return nil, contract.ErrUnsupported
				}
			}
			p.mixed = p.mixed || len(col.FieldTypes) > 1
			add(col, "field")
			fields++
		}
		if col.Role != "field" {
			add(col, "tag")
		}
	}
	if fields == 0 {
		return nil, contract.ErrUnsupported
	}
	if len(p.columns) > 256 || len(p.candidateAliases) > ColumnLimit {
		return nil, ErrBounds
	}
	return p, nil
}
func (p *dataPlan) query(name, where, order string, candidates bool, limit int, offset int64) string {
	expressions := p.expressions
	if candidates {
		expressions = p.candidates
	}
	q := "SELECT " + strings.Join(expressions, ", ") + " FROM " + quoteIdentifier(name)
	if where != "" {
		q += " WHERE " + where
	}
	q += " ORDER BY time " + order
	if limit > 0 {
		q += fmt.Sprintf(" LIMIT %d", limit)
	}
	if offset > 0 {
		q += fmt.Sprintf(" OFFSET %d", offset)
	}
	return q
}

type dataPoint struct {
	ns       int64
	identity string
	cells    []contract.Cell
}

func decodeDataPoints(result InfluxQLResult, p *dataPlan, candidates bool, name string) ([]dataPoint, error) {
	if len(result.Statements) != 1 {
		return nil, ErrProtocol
	}
	series := result.Statements[0].Series
	if len(series) == 0 {
		return nil, nil
	}
	aliases, tags := p.aliases, p.tags
	if candidates {
		aliases, tags = p.candidateAliases, p.candidateTags
	}
	if len(series) != 1 || series[0].Name != name || len(series[0].Tags) != 0 || !slices.Equal(series[0].Columns, aliases) {
		return nil, ErrProtocol
	}
	out := make([]dataPoint, 0, len(series[0].Values))
	seen := map[string]bool{}
	for _, row := range series[0].Values {
		ns, err := strconv.ParseInt(string(row[0]), 10, 64)
		if err != nil || ns < -9223372036854775806 || ns > 9223372036854775806 {
			return nil, ErrProtocol
		}
		point := dataPoint{ns: ns, cells: make([]contract.Cell, len(row))}
		identity := []json.RawMessage{row[0]}
		for _, i := range tags {
			if string(row[i]) != "null" {
				var tag string
				if json.Unmarshal(row[i], &tag) != nil {
					return nil, ErrProtocol
				}
			}
			identity = append(identity, row[i])
		}
		raw, _ := json.Marshal(identity)
		point.identity = string(raw)
		if seen[point.identity] {
			return nil, ErrProtocol
		}
		seen[point.identity] = true
		for i, value := range row {
			cell, err := scalar(value)
			if err != nil {
				return nil, err
			}
			if i == 0 {
				cell = contract.Cell{Kind: contract.DateTime, Text: time.Unix(0, ns).UTC().Format(time.RFC3339Nano)}
			} else if !candidates && cell.Kind != contract.Null {
				switch p.columns[i].ValueKind {
				case contract.Floating:
					if cell.Kind != contract.Integer && cell.Kind != contract.Decimal {
						return nil, ErrProtocol
					}
					cell.Kind = contract.Floating
				case contract.Integer, contract.Boolean:
					if cell.Kind != p.columns[i].ValueKind {
						return nil, ErrProtocol
					}
				}
			}
			point.cells[i] = cell
		}
		out = append(out, point)
	}
	return out, nil
}
