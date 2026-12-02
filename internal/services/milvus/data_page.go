package milvus

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func (l *dataLease) page(ctx context.Context, id int64, db, name string, o contract.DataOptions) (page *contract.DataPage, err error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	selection, e := selectionOptions(o)
	if e != nil {
		return nil, e
	}
	// Browse reserves one native lookahead row; search fetches a bounded prefix.
	if o.Object != l.object || o.Offset < 0 || o.Offset >= 16384 || o.Limit < 1 || o.Limit > contract.DataMaxPageSize || (!selection.search && o.Offset > 16384-int64(o.Limit)-1) {
		return nil, ErrBounds
	}
	if !l.pageMu.TryLock() {
		return nil, ErrBusy
	}
	defer l.pageMu.Unlock()
	l.mu.Lock()
	lost, closed := l.pageLost, l.closed
	l.mu.Unlock()
	if closed {
		return nil, contract.ErrRevoked
	}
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
	c, closeClient, e := l.client(ctx)
	if e != nil {
		return nil, e
	}
	defer closeClient()
	var observations []Receipt
	defer func() {
		if err == nil {
			return
		}
		submitted := false
		for _, r := range observations {
			submitted = submitted || r.Submitted
		}
		if !submitted {
			return
		}
		raw, e := json.Marshal(struct {
			Object   contract.ObjectRef
			Requests []Receipt
		}{l.object, observations})
		if e == nil {
			err = &contract.DataReadError{Object: l.object, NativeJSON: string(raw), Err: err}
		}
	}()
	collection, metadata, e := l.original(c, ctx)
	observations = append(observations, metadata.Clone())
	if e != nil {
		return nil, e
	}
	operation, body, e := selection.request(collection, o)
	if e != nil {
		return nil, e
	}
	start := time.Now()
	receipt, e := c.native(ctx, operation, body)
	observations = append(observations, receipt.Clone())
	if e != nil {
		return nil, e
	}
	if selection.search {
		return l.searchPage(ctx, c, collection, metadata, receipt, o, db, start, body["limit"].(int), &observations)
	}
	records, names, e := parseDataRecords(receipt.Body, collection, nil, o.Limit+1)
	if e != nil {
		return nil, e
	}
	_, after, e := l.original(c, ctx)
	observations = append(observations, after.Clone())
	if e != nil {
		return nil, e
	}
	editable := writableCollection(collection)
	columns := dataColumns(collection, names)
	kinds := make([]string, len(columns))
	for i, v := range columns {
		kinds[i] = v.DataType
	}
	page = &contract.DataPage{Object: l.object, Database: db, Table: name, Columns: names, ColumnKinds: kinds, ColumnMetadata: columns, Editable: &editable, EditKinds: []string{}, FilterColumns: []string{}, SortColumns: []string{}, Offset: o.Offset, Limit: o.Limit, HasMore: len(records) > o.Limit, LiveRead: true, PagingMode: "offset", StableOrder: false, QuerySQL: "POST /v2/vectordb/entities/query", ReadNotice: "实时分页可能重复或遗漏记录；集合计数独立读取。"}
	if editable {
		page.EditKinds = []string{"insert", "update", "delete"}
		page.ColumnEditKinds = map[string][]string{}
		for _, column := range columns {
			kinds := []string{"insert", "update"}
			if column.Key == "PRI" {
				kinds = []string{"insert"}
			}
			page.ColumnEditKinds[column.Name] = kinds
		}
	}
	raw, _ := json.Marshal(struct {
		Object                 contract.ObjectRef
		Before, Records, After Receipt
	}{l.object, metadata, receipt, after})
	page.NativeReadJSON = string(raw)
	budget := ResponseLimit
	for _, record := range records[:min(len(records), o.Limit)] {
		row, snapshot, e := l.preview(record, names, &budget)
		if e != nil {
			return nil, e
		}
		snapshot.Ref.Database = db
		page.Rows = append(page.Rows, row)
		page.RowSnapshots = append(page.RowSnapshots, snapshot)
		ref := snapshot.Ref
		page.RowRefs = append(page.RowRefs, &ref)
	}
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	page.CompletedAt = time.Now()
	page.Duration = time.Since(start)
	return page, nil
}
