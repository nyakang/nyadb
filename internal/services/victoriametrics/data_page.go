package victoriametrics

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func validateDataReadOptions(o contract.DataOptions) error {
	if o.After != nil || o.UseKeyset || o.Condition != nil || len(o.Filters) > 0 || len(o.Sorts) > 0 || o.FilterColumn != "" || o.FilterValue != "" || o.FilterMode != "" || o.SortColumn != "" || o.SortDescending {
		return contract.ErrUnsupported
	}
	return nil
}
func metricColumns(p Result) ([]contract.StructureColumn, error) {
	if len(p.Columns) > 256 || len(p.Rows) > 100000 || len(p.Columns)*len(p.Rows) > 1<<20 {
		return nil, ErrBounds
	}
	out := make([]contract.StructureColumn, len(p.Columns))
	for i, c := range p.Columns {
		kind := contract.Text
		if c.Kind == "unix_seconds" {
			kind = contract.Decimal
		}
		out[i] = contract.StructureColumn{Name: c.Name, Type: c.Kind, DataType: c.Kind, ValueKind: kind, Nullable: c.Kind == "label" || c.Kind == "metric_name", Position: int64(i + 1)}
	}
	return out, nil
}
func metricRow(row []any) ([]contract.Cell, error) {
	cells := make([]contract.Cell, len(row))
	for i, v := range row {
		switch value := v.(type) {
		case nil:
			cells[i] = contract.Cell{Kind: contract.Null}
		case json.Number:
			cells[i] = contract.Cell{Kind: contract.Decimal, Text: string(value)}
		case string:
			cells[i] = contract.Cell{Kind: contract.Text, Text: value}
		default:
			return nil, ErrProtocol
		}
		if len(cells[i].Text) > 1<<20 {
			return nil, ErrBounds
		}
	}
	return cells, nil
}
func (l *dataLease) page(ctx context.Context, id int64, db, name string, o contract.DataOptions) (page *contract.DataPage, err error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	if o.Object != l.object || o.Offset < 0 || o.Offset > 100000 || o.Limit < 1 || o.Limit > contract.DataMaxPageSize {
		return nil, ErrInvalid
	}
	if e := validateDataReadOptions(o); e != nil {
		return nil, e
	}
	if !l.pageMu.TryLock() {
		return nil, ErrBusy
	}
	defer l.pageMu.Unlock()
	l.mu.Lock()
	lost := l.pageLost
	l.mu.Unlock()
	if lost {
		return nil, ErrRetired
	}
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	defer func() {
		if err != nil {
			l.mu.Lock()
			l.pageLost = true
			l.mu.Unlock()
		}
	}()
	c, e := l.s.open(ctx)
	if e != nil {
		return nil, e
	}
	defer c.Close()
	query, e := c.MetricRangeQuery(name)
	if e != nil {
		return nil, e
	}
	start := time.Now()
	result, receipt, e := c.Query(ctx, Query{Expression: query})
	if e != nil {
		return nil, e
	}
	columns, e := metricColumns(result)
	if e != nil {
		return nil, e
	}
	startRow := min(int(o.Offset), len(result.Rows))
	endRow := min(startRow+o.Limit, len(result.Rows))
	rows := make([][]contract.Cell, endRow-startRow)
	for i, row := range result.Rows[startRow:endRow] {
		rows[i], e = metricRow(row)
		if e != nil {
			return nil, e
		}
	}
	editable := false
	page = &contract.DataPage{Object: l.object, Database: db, Table: name, ColumnMetadata: slices.Clone(columns), Editable: &editable, EditKinds: []string{}, FilterColumns: []string{}, SortColumns: []string{}, Offset: o.Offset, Limit: o.Limit, HasMore: endRow < len(result.Rows), LiveRead: true, PagingMode: "offset", QuerySQL: query, ReadNotice: metricReadNotice}
	for _, col := range columns {
		page.Columns = append(page.Columns, col.Name)
		page.ColumnKinds = append(page.ColumnKinds, string(col.ValueKind))
	}
	raw, _ := json.Marshal(struct {
		Object contract.ObjectRef
		Query  Receipt
	}{l.object, receipt})
	page.NativeReadJSON = string(raw)
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil, contract.ErrRevoked
	}
	l.observation++
	l.columns = columns
	l.rows = rows
	l.pageReceipt = receipt.Clone()
	budget := ResponseLimit
	for i, row := range rows {
		preview, snapshot, e := l.previewLocked(i, row, db, &budget)
		if e != nil {
			l.columns = nil
			l.rows = nil
			return nil, e
		}
		page.Rows = append(page.Rows, preview)
		page.RowSnapshots = append(page.RowSnapshots, snapshot)
		ref := snapshot.Ref
		page.RowRefs = append(page.RowRefs, &ref)
	}
	page.CompletedAt = time.Now()
	page.Duration = time.Since(start)
	return page, nil
}
