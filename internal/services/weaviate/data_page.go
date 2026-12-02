package weaviate

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func (l *dataLease) page(ctx context.Context, id int64, db, name string, o contract.DataOptions) (page *contract.DataPage, err error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	if o.Object != l.object || o.Offset < 0 || o.Offset > 1<<31 || o.Limit < 1 || o.Limit > contract.DataMaxPageSize {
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
	c, close, e := l.client(ctx)
	if e != nil {
		return nil, e
	}
	defer close()
	_, metadata, e := l.original(c, ctx)
	if e != nil {
		return nil, e
	}
	start := time.Now()
	receipt, e := c.Objects(ctx, name, "", int(o.Offset), o.Limit+1)
	if e != nil {
		return nil, e
	}
	records, e := parseDataRecords(receipt.Body, name, o.Limit+1)
	if e != nil {
		return nil, e
	}
	editable := false
	kinds := make([]string, len(dataKinds))
	for i, k := range dataKinds {
		kinds[i] = string(k)
	}
	page = &contract.DataPage{Object: l.object, Database: db, Table: name, Columns: slices.Clone(dataNames), ColumnKinds: kinds, ColumnMetadata: dataColumns(), Editable: &editable, EditKinds: []string{}, FilterColumns: []string{}, SortColumns: []string{}, Offset: o.Offset, Limit: o.Limit, HasMore: len(records) > o.Limit, LiveRead: true, PagingMode: "offset", StableOrder: false, KeysetAvailable: false, QuerySQL: receipt.Request.Method + " " + receipt.Request.Path, ReadNotice: "实时分页可能重复或遗漏记录；集合计数独立读取。"}
	raw, _ := json.Marshal(struct {
		Object            contract.ObjectRef
		Metadata, Records Receipt
	}{l.object, metadata, receipt})
	page.NativeReadJSON = string(raw)
	budget := ResponseLimit
	for _, record := range records[:min(len(records), o.Limit)] {
		row, snapshot, e := l.preview(record, &budget)
		if e != nil {
			return nil, e
		}
		page.Rows = append(page.Rows, row)
		snapshot.Ref.Database = db
		page.RowSnapshots = append(page.RowSnapshots, snapshot)
		ref := snapshot.Ref
		page.RowRefs = append(page.RowRefs, &ref)
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	page.CompletedAt = time.Now()
	page.Duration = time.Since(start)
	return page, nil
}

func validateDataReadOptions(o contract.DataOptions) error {
	if o.After != nil || o.UseKeyset || o.Condition != nil || len(o.Filters) != 0 || len(o.Sorts) != 0 || o.SortColumn != "" || o.SortDescending || o.FilterColumn != "" || o.FilterMode != "" || o.FilterValue != "" {
		return contract.ErrUnsupported
	}
	return nil
}
