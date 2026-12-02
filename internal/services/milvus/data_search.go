package milvus

import (
	"context"
	"encoding/json"
	"math"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// Search observations have no original entity references: Milvus overwrites
// an entity's distance field (even a primary key) with the native search score.
func (l *dataLease) searchPage(ctx context.Context, c *Client, collection Collection, before, receipt Receipt, o contract.DataOptions, db string, start time.Time, requested int, observations *[]Receipt) (*contract.DataPage, error) {
	body, e := envelope(receipt.Body)
	if e != nil {
		return nil, e
	}
	var rows []map[string]any
	if decode(body["data"], &rows) != nil || rows == nil || len(rows) > requested {
		return nil, ErrProtocol
	}
	for _, row := range rows {
		if row == nil {
			return nil, ErrProtocol
		}
		score, ok := row["distance"].(json.Number)
		if !ok {
			return nil, ErrProtocol
		}
		number, e := score.Float64()
		if e != nil || math.IsInf(number, 0) || math.IsNaN(number) {
			return nil, ErrProtocol
		}
	}
	projection, e := Project(receipt)
	if e != nil {
		return nil, e
	}
	if len(projection.Columns) == 0 {
		projection.Columns = []string{"distance"}
		for _, f := range collection.Fields {
			if f.PrimaryKey && f.Name != "distance" {
				projection.Columns = append(projection.Columns, f.Name)
			}
		}
	}
	fields := map[string]Field{}
	for _, f := range collection.Fields {
		fields[f.Name] = f
	}
	columns := dataColumns(collection, projection.Columns)
	kinds := make([]string, len(columns))
	for i := range columns {
		columns[i].Generated = true
		if columns[i].Name == "distance" {
			columns[i].Type = "search score"
			columns[i].DataType = "search score"
			columns[i].Key = ""
			columns[i].ValueKind = contract.Floating
		}
		kinds[i] = columns[i].DataType
	}
	editable := false
	p := &contract.DataPage{Object: l.object, Database: db, Table: l.object.Name, Columns: projection.Columns, ColumnMetadata: columns, ColumnKinds: kinds, Editable: &editable, EditKinds: []string{}, FilterColumns: []string{}, SortColumns: []string{}, Offset: o.Offset, Limit: o.Limit, HasMore: int64(len(rows)) > o.Offset+int64(o.Limit), LiveRead: true, PagingMode: "offset", QuerySQL: "POST /v2/vectordb/entities/search", ReadNotice: "搜索结果中的 distance 是搜索分数，不代表实体同名字段；搜索行不可用于编辑或字段续读。集合计数独立读取。"}
	budget := ResponseLimit
	startRow := min(int(o.Offset), len(projection.Rows))
	for _, values := range projection.Rows[startRow:min(len(projection.Rows), startRow+o.Limit)] {
		row := make([]contract.DataCell, len(values))
		for i, raw := range values {
			value, e := dataCell(raw)
			if fields[projection.Columns[i]].Type == "Geometry" && raw != nil {
				value, e = geometryCell(raw)
			}
			if f := fields[projection.Columns[i]]; f.Type == "Array" && raw != nil {
				value, e = arrayCell(f, raw)
			}
			if f := fields[projection.Columns[i]]; supportedVector(f) && raw != nil {
				value, e = vectorCell(f, raw)
			}
			if e != nil {
				return nil, e
			}
			if projection.Columns[i] == "distance" {
				value.Kind = contract.Floating
			}
			runes := []rune(value.Text)
			if len(runes) > 1024 {
				value.Text = string(runes[:1024])
				value.Truncated = true
			}
			budget -= len(value.Text)*2 + 256
			if budget < 0 {
				return nil, ErrBounds
			}
			row[i] = contract.DataCell{Value: &value, Text: value.Text, Null: value.Kind == contract.Null, Truncated: value.Truncated}
		}
		p.Rows = append(p.Rows, row)
	}
	_, after, e := l.original(c, ctx)
	*observations = append(*observations, after.Clone())
	if e != nil {
		return nil, e
	}
	raw, _ := json.Marshal(struct {
		Object                contract.ObjectRef
		Before, Search, After Receipt
	}{l.object, before, receipt, after})
	p.NativeReadJSON = string(raw)
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	p.CompletedAt = time.Now()
	p.Duration = time.Since(start)
	return p, nil
}
