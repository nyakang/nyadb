package chromadb

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func uniqueJSON(d *json.Decoder) error {
	token, e := d.Token()
	if e != nil {
		return ErrInvalid
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			token, e := d.Token()
			key, ok := token.(string)
			if e != nil || !ok || seen[key] {
				return ErrInvalid
			}
			seen[key] = true
			if uniqueJSON(d) != nil {
				return ErrInvalid
			}
		}
	case '[':
		for d.More() {
			if uniqueJSON(d) != nil {
				return ErrInvalid
			}
		}
	default:
		return ErrInvalid
	}
	_, e = d.Token()
	return e
}
func dataSelector(raw string) (map[string]json.RawMessage, error) {
	if len(raw) > 64<<10 {
		return nil, ErrBounds
	}
	d := json.NewDecoder(bytes.NewBufferString(raw))
	d.UseNumber()
	if uniqueJSON(d) != nil {
		return nil, ErrInvalid
	}
	if _, e := d.Token(); e != io.EOF {
		return nil, ErrInvalid
	}
	var fields map[string]json.RawMessage
	if decode([]byte(raw), &fields) != nil || fields == nil {
		return nil, ErrInvalid
	}
	for key, value := range fields {
		if key != "where" && key != "where_document" {
			return nil, contract.ErrUnsupported
		}
		value = bytes.TrimSpace(value)
		if len(value) == 0 || value[0] != '{' {
			return nil, ErrInvalid
		}
	}
	return fields, nil
}
func validateDataSelector(raw string) error { _, e := dataSelector(raw); return e }
func dataQuery(o contract.DataOptions) (map[string]json.RawMessage, error) {
	if len(o.Sorts) != 0 || o.SortColumn != "" || o.SortDescending || o.After != nil || o.UseKeyset || len(o.Filters) != 0 || o.Condition != nil {
		return nil, contract.ErrUnsupported
	}
	if o.FilterColumn == "" && o.FilterMode == "" && o.FilterValue == "" {
		return map[string]json.RawMessage{}, nil
	}
	if o.FilterColumn != "metadata" || o.FilterMode != "chromadb_where" {
		return nil, contract.ErrUnsupported
	}
	return dataSelector(o.FilterValue)
}
func (l *dataLease) page(ctx context.Context, id int64, db, name string, o contract.DataOptions) (page *contract.DataPage, err error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	if o.Object != l.object || o.Offset < 0 || o.Offset > 1<<31 || o.Limit < 1 || o.Limit > contract.DataMaxPageSize {
		return nil, ErrInvalid
	}
	query, e := dataQuery(o)
	if e != nil {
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
	c, closeClient, e := l.client(ctx)
	if e != nil {
		return nil, e
	}
	defer closeClient()
	_, metadata, e := l.original(c, ctx)
	if e != nil {
		return nil, e
	}
	request := map[string]any{"include": dataInclude(), "offset": o.Offset, "limit": o.Limit + 1}
	for key, value := range query {
		request[key] = value
	}
	body, e := json.Marshal(request)
	if e != nil {
		return nil, ErrInvalid
	}
	start := time.Now()
	receipt, e := c.Records(ctx, Collection{ID: l.object.Name, Tenant: l.object.Catalog, Database: l.object.Schema}, "get", body)
	if e != nil {
		return nil, e
	}
	records, e := parseDataRecords(receipt.Body, o.Limit+1)
	if e != nil {
		return nil, e
	}
	editable := false
	page = &contract.DataPage{Object: l.object, Database: db, Table: name, Columns: slices.Clone(dataNames), ColumnKinds: []string{"text", "text", "json", "json", "text"}, ColumnMetadata: dataColumns(), Editable: &editable, EditKinds: []string{}, FilterColumns: []string{}, SortColumns: []string{}, Offset: o.Offset, Limit: o.Limit, HasMore: len(records) > o.Limit, LiveRead: true, PagingMode: "offset", StableOrder: false, KeysetAvailable: false, QuerySQL: "POST " + l.path() + "/get", ReadNotice: "实时分页可能重复或遗漏记录；表格导出使用当前过滤，完整 JSONL 与计数覆盖整个集合。"}
	native, _ := json.Marshal(struct {
		Object            contract.ObjectRef
		Metadata, Records Receipt
	}{l.object, metadata, receipt})
	page.NativeReadJSON = string(native)
	budget := ResponseLimit
	for _, record := range records[:min(len(records), o.Limit)] {
		row, snapshot, e := l.preview(record, &budget)
		if e != nil {
			return nil, e
		}
		page.Rows = append(page.Rows, row)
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
