package influxdb3

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func quoteIdentifier(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

func validateDataReadOptions(o contract.DataOptions) error {
	if o.After != nil || o.UseKeyset || o.Condition != nil || len(o.Filters) > 0 || len(o.Sorts) > 0 || o.FilterColumn != "" || o.FilterValue != "" || o.FilterMode != "" || o.SortColumn != "" || o.SortDescending {
		return contract.ErrUnsupported
	}
	return nil
}

// Metadata supplies columns omitted from native JSON, including an entirely
// empty result. Time is an ordering column, never a unique row identity.
func tableColumns(native []Column) []contract.StructureColumn {
	columns := make([]contract.StructureColumn, len(native))
	for i, col := range native {
		kind := contract.Text
		switch col.DataType {
		case "Boolean":
			kind = contract.Boolean
		case "Int8", "Int16", "Int32", "Int64", "UInt8", "UInt16", "UInt32", "UInt64":
			kind = contract.Integer
		case "Float16", "Float32", "Float64":
			kind = contract.Decimal
		}
		columns[i] = contract.StructureColumn{Name: col.Name, Type: col.DataType, DataType: col.DataType, ValueKind: kind, Nullable: col.Nullable, Position: int64(i + 1)}
	}
	return columns
}

func tableRows(native []Row, columns []contract.StructureColumn) ([][]contract.Cell, error) {
	grid, e := queryProjection(native)
	if e != nil {
		return nil, e
	}
	indices := make(map[string]int, len(columns))
	for i, col := range columns {
		indices[col.Name] = i
	}
	rows := make([][]contract.Cell, len(grid.Rows))
	for i, row := range grid.Rows {
		cells := make([]contract.Cell, len(columns))
		for j := range cells {
			cells[j].Kind = contract.Null
		}
		for j, value := range row {
			index, ok := indices[grid.Columns[j].Name]
			if !ok {
				return nil, ErrProtocol
			}
			cells[index] = value.Clone()
		}
		for j, col := range columns {
			if !col.Nullable && cells[j].Kind == contract.Null {
				return nil, ErrProtocol
			}
		}
		rows[i] = cells
	}
	return rows, nil
}

func (l *dataLease) page(ctx context.Context, id int64, db, name string, o contract.DataOptions) (page *contract.DataPage, err error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	if o.Object != l.object || o.Offset < 0 || o.Offset > 1000000 || o.Limit < 1 || o.Limit > contract.DataMaxPageSize {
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
	start := time.Now()
	nativeColumns, metadataReceipt, e := c.Columns(ctx, db, name)
	if e != nil {
		return nil, e
	}
	if len(nativeColumns) == 0 || len(nativeColumns) > 256 {
		return nil, ErrProtocol
	}
	columns := tableColumns(nativeColumns)
	if !slices.ContainsFunc(columns, func(c contract.StructureColumn) bool { return c.Name == "time" }) {
		return nil, contract.ErrUnsupported
	}
	query := fmt.Sprintf("SELECT * FROM %s ORDER BY %s DESC LIMIT %d OFFSET %d", quoteIdentifier(l.object.Schema)+"."+quoteIdentifier(name), quoteIdentifier("time"), o.Limit+1, o.Offset)
	native, receipt, e := c.Query(ctx, db, query)
	if e != nil {
		return nil, e
	}
	if len(native) > o.Limit+1 {
		return nil, ErrProtocol
	}
	hasMore := len(native) > o.Limit
	rows, e := tableRows(native[:min(len(native), o.Limit)], columns)
	if e != nil {
		return nil, e
	}
	editable := false
	page = &contract.DataPage{Object: l.object, Database: db, Table: name, ColumnMetadata: slices.Clone(columns), Editable: &editable, EditKinds: []string{}, FilterColumns: []string{}, SortColumns: []string{}, Offset: o.Offset, Limit: o.Limit, HasMore: hasMore, LiveRead: true, PagingMode: "offset", QuerySQL: query, ReadNotice: tableReadNotice}
	for _, col := range columns {
		page.Columns = append(page.Columns, col.Name)
		page.ColumnKinds = append(page.ColumnKinds, string(col.ValueKind))
	}
	raw, _ := json.Marshal(struct {
		Object          contract.ObjectRef
		Metadata, Query Receipt
	}{l.object, metadataReceipt, receipt})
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
