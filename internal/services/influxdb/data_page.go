package influxdb

import (
	"context"
	"slices"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func (l *dataLease) page(ctx context.Context, id int64, db, name string, o contract.DataOptions) (page *contract.DataPage, err error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	db = l.object.Catalog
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
	started := time.Now()
	limit := o.Limit
	o.Limit++
	columns, points, trace, e := readData(ctx, c, l.object, o)
	if e != nil {
		return nil, e
	}
	hasMore := len(points) > limit
	points = points[:min(len(points), limit)]
	rows := make([][]contract.Cell, len(points))
	for i, point := range points {
		rows[i] = point.cells
	}
	editable := false
	page = &contract.DataPage{Object: l.object, Database: db, Table: name, ColumnMetadata: slices.Clone(columns), Editable: &editable, EditKinds: []string{}, FilterColumns: []string{}, SortColumns: []string{"time"}, Offset: o.Offset, Limit: limit, HasMore: hasMore, LiveRead: true, PagingMode: "offset", QuerySQL: "InfluxQL " + quoteIdentifier(name) + " ORDER BY time " + dataOrder(o), ReadNotice: tableReadNotice, NativeReadJSON: trace.json()}
	for _, column := range columns {
		page.Columns = append(page.Columns, column.Name)
		page.ColumnKinds = append(page.ColumnKinds, string(column.ValueKind))
	}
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
	l.pageReceipt = page.NativeReadJSON
	budget := ResponseLimit
	for i, row := range rows {
		preview, snapshot, e := l.previewLocked(i, row, db, &budget)
		if e != nil {
			l.columns = nil
			l.rows = nil
			l.pageReceipt = ""
			return nil, e
		}
		page.Rows = append(page.Rows, preview)
		page.RowSnapshots = append(page.RowSnapshots, snapshot)
		ref := snapshot.Ref
		page.RowRefs = append(page.RowRefs, &ref)
	}
	if l.s.config.Version == 1 && !l.writeBlocked {
		page.EditKinds = []string{"delete"}
		page.ReadOnlyRows = map[int]bool{}
		for i, row := range rows {
			if _, e := deleteWhere(columns, row); e != nil {
				page.ReadOnlyRows[i] = true
			} else {
				editable = true
			}
		}
	}
	page.CompletedAt = time.Now()
	page.Duration = time.Since(started)
	return page, nil
}
