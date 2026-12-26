package dynamodb

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func (l *dataLease) boundary(offset int64, cursor *ItemCursor) (*contract.DataCursor, error) {
	native := cursor.NativeKey()
	token := l.sign(struct {
		Sequence  uint64
		Offset    int64
		Limit     int
		Selection string
		Key       json.RawMessage
	}{l.sequence, offset, l.limit, l.selection, native})
	public := contract.DataCursor{Offset: offset, Database: l.object.Catalog, Table: l.object.Name, RuleSignature: token}
	if _, ok := l.boundaries[token]; !ok {
		if len(l.boundaries) >= 128 {
			return nil, ErrBounds
		}
		l.boundaries[token] = dataBoundary{public: public, native: cursor.Clone()}
	}
	return &public, nil
}
func (l *dataLease) page(ctx context.Context, id int64, db, name string, o contract.DataOptions) (page *contract.DataPage, err error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	selection, e := selectionOptions(o)
	if e != nil {
		return nil, e
	}
	if o.Object != l.object || o.Offset < 0 || o.Limit < 1 || o.Limit > contract.DataMaxPageSize {
		return nil, ErrInvalid
	}
	raw, _ := json.Marshal(selection)
	signature := string(raw)
	if !l.pageMu.TryLock() {
		return nil, ErrBusy
	}
	defer l.pageMu.Unlock()
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	if l.retired {
		return nil, ErrRetired
	}
	var start *ItemCursor
	if o.After != nil {
		b, ok := l.boundaries[o.After.RuleSignature]
		if !ok || !reflect.DeepEqual(*o.After, b.public) || o.After.Offset != o.Offset || l.selection != signature || l.limit != o.Limit {
			return nil, ErrInvalid
		}
		start = b.native.Clone()
	} else if o.Offset != 0 {
		return nil, ErrInvalid
	}
	var receipts []Receipt
	defer func() {
		if err != nil {
			l.retired = true
			err = l.readFailure(receipts, err)
		}
	}()
	began := time.Now()
	if o.After == nil {
		if l.client != nil {
			l.client.Close()
		}
		l.client = nil
		l.reader = nil
		l.boundaries = map[string]dataBoundary{}
		l.client, e = l.s.open(ctx)
		if e != nil {
			return nil, e
		}
		table, e := l.original(ctx, l.client, &receipts)
		if e != nil {
			return nil, e
		}
		request, e := CompileRead(table, selection.Filter, selection.Sort)
		if e != nil {
			return nil, e
		}
		l.reader, e = NewItemReader(l.client, table, request)
		if e != nil {
			return nil, e
		}
		l.sequence++
		l.selection = signature
		l.limit = o.Limit
	}
	current, e := l.boundary(o.Offset, start)
	if e != nil {
		return nil, e
	}
	result, e := l.reader.Read(ctx, start, o.Limit)
	receipts = append(receipts, result.Receipts...)
	if e != nil {
		return nil, e
	}
	if _, e = l.original(ctx, l.client, &receipts); e != nil {
		return nil, e
	}
	editable := l.reader.completeItems
	editKinds := []string(nil)
	columnEditKinds := map[string][]string(nil)
	if editable {
		editKinds = []string{"insert", "update", "delete", "replace"}
		columnEditKinds = map[string][]string{
			"key":      {"insert", "update"},
			"document": {"insert", "update"},
		}
	}
	page = &contract.DataPage{Object: l.object, Database: db, Table: name, Columns: []string{"key", "document"}, ColumnKinds: []string{"DynamoDB composite key", "DynamoDB typed document"}, ColumnMetadata: dataColumns(), Editable: &editable, EditKinds: editKinds, ColumnEditKinds: columnEditKinds, FilterColumns: []string{}, SortColumns: []string{}, Offset: o.Offset, Limit: o.Limit, HasMore: result.Next != nil, PagingMode: "cursor", LiveRead: true, CurrentCursor: current, QuerySQL: "DynamoDB " + l.reader.request.Operation, ReadNotice: "实时原生游标读取；分页和全表计数是独立观测结果。", NativeReadJSON: l.readEvidence(receipts)}
	if result.Next != nil {
		page.NextCursor, e = l.boundary(o.Offset+int64(o.Limit), result.Next)
		if e != nil {
			return nil, e
		}
	}
	budget := ResponseLimit
	for _, record := range result.Records {
		row, snapshot, e := l.preview(record, &budget)
		if e != nil {
			return nil, e
		}
		page.Rows = append(page.Rows, row)
		page.RowSnapshots = append(page.RowSnapshots, snapshot)
		ref := snapshot.Ref
		page.RowRefs = append(page.RowRefs, &ref)
		if !record.Complete {
			page.ReadWarning = "二级索引投影不完整；读取完整原表条目须显式操作并核验。"
		}
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	page.CompletedAt = time.Now()
	page.Duration = time.Since(began)
	return page, nil
}
