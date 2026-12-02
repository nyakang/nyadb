package influxdb

import (
	"encoding/base64"
	"encoding/json"
	"github.com/nyakang/nyadb/internal/db/contract"
	"sort"
	"strings"
)

func scalar(raw json.RawMessage) (contract.Cell, error) {
	c := contract.Cell{Kind: contract.Text}
	if len(raw) == 0 || len(raw) > 1<<20 {
		return c, ErrBounds
	}
	switch raw[0] {
	case 'n':
		c.Kind = contract.Null
	case '"':
		if json.Unmarshal(raw, &c.Text) != nil {
			return c, ErrProtocol
		}
	case 't', 'f':
		c.Kind = contract.Boolean
		c.Text = string(raw)
	default:
		c.Kind = contract.Integer
		if strings.ContainsAny(string(raw), ".eE") {
			c.Kind = contract.Decimal
		}
		c.Text = string(raw)
	}
	return c, nil
}
func influxQLProjection(result InfluxQLResult) ([]contract.ResultSet, error) {
	sets := []contract.ResultSet{}
	rows, cells := 0, 0
	for _, statement := range result.Statements {
		if len(statement.Series) == 0 {
			sets = append(sets, contract.ResultSet{AffectedRows: -1})
		}
		for _, series := range statement.Series {
			tags := make([]string, 0, len(series.Tags))
			for name := range series.Tags {
				tags = append(tags, name)
			}
			sort.Strings(tags)
			if len(series.Columns)+len(tags) > 256 {
				return sets, ErrBounds
			}
			set := contract.ResultSet{AffectedRows: -1}
			for _, name := range series.Columns {
				set.Columns = append(set.Columns, contract.Column{Name: name, DatabaseType: "native InfluxQL scalar", Nullable: true})
			}
			for _, name := range tags {
				set.Columns = append(set.Columns, contract.Column{Name: name, DatabaseType: "native series tag", Nullable: false})
			}
			for _, values := range series.Values {
				rows++
				cells += len(set.Columns)
				if rows > 10000 || cells > CellLimit {
					return sets, ErrBounds
				}
				row := make([]contract.Cell, 0, len(set.Columns))
				for _, v := range values {
					c, e := scalar(v)
					if e != nil {
						return sets, e
					}
					row = append(row, c)
				}
				for _, name := range tags {
					row = append(row, contract.Cell{Kind: contract.Text, Text: series.Tags[name]})
				}
				set.Rows = append(set.Rows, row)
			}
			sets = append(sets, set)
		}
	}
	return sets, nil
}
func fluxProjection(result FluxResult) ([]contract.ResultSet, error) {
	sets := []contract.ResultSet{}
	if len(result.Tables) == 0 {
		sets = append(sets, contract.ResultSet{AffectedRows: -1})
	}
	rows, cells := 0, 0
	for _, table := range result.Tables {
		if len(table.Columns) > 256 {
			return sets, ErrBounds
		}
		set := contract.ResultSet{AffectedRows: -1}
		for i, name := range table.Columns {
			set.Columns = append(set.Columns, contract.Column{Name: name, DatabaseType: table.Types[i], Nullable: true})
		}
		for _, values := range table.Rows {
			rows++
			cells += len(values)
			if rows > 10000 || cells > CellLimit {
				return sets, ErrBounds
			}
			row := make([]contract.Cell, len(values))
			for i, value := range values {
				c := contract.Cell{Kind: contract.Text, Text: value.Value}
				if len(value.Value) > 1<<20 {
					return sets, ErrBounds
				}
				if value.Null {
					c.Kind = contract.Null
					c.Text = ""
				} else {
					switch table.Types[i] {
					case "long", "unsignedLong":
						c.Kind = contract.Integer
					case "double":
						c.Kind = contract.Floating
					case "boolean":
						c.Kind = contract.Boolean
					case "dateTime:RFC3339", "dateTime:RFC3339Nano":
						c.Kind = contract.DateTime
					case "base64Binary":
						c.Kind = contract.Binary
						c.Text = ""
						var e error
						c.Bytes, e = base64.StdEncoding.DecodeString(value.Value)
						if e != nil {
							return sets, ErrProtocol
						}
					}
				}
				row[i] = c
			}
			set.Rows = append(set.Rows, row)
		}
		sets = append(sets, set)
	}
	return sets, nil
}
