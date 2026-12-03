package dynamodb

import (
	"context"
	"encoding/json"
	"math"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func (l *dataLease) count(ctx context.Context, id int64, db, name string) (*contract.DataCount, error) {
	return l.countFilter(ctx, id, db, name, nil)
}
func dataCountRequest(o contract.DataOptions) (contract.DataCountRequest, error) {
	selection, e := selectionOptions(o)
	if e != nil {
		return contract.DataCountRequest{}, e
	}
	var filter map[string]json.RawMessage
	if decodeNativeJSON(selection.Filter, &filter, 64<<10) != nil || filter == nil {
		return contract.DataCountRequest{}, ErrInvalid
	}
	raw, e := json.Marshal(filter)
	if e != nil {
		return contract.DataCountRequest{}, ErrInvalid
	}
	return contract.DataCountRequest{Object: o.Object, FilterColumn: "_dynamodb_filter", FilterMode: "dynamodb_filter", FilterValue: string(raw)}, nil
}
func (l *dataLease) filteredCount(ctx context.Context, id int64, db, name string, request contract.DataCountRequest) (*contract.DataFilteredCount, error) {
	request = request.Clone()
	if request.Object != l.object || request.FilterColumn != "_dynamodb_filter" || request.FilterMode != "dynamodb_filter" || request.Condition != nil || len(request.Filters) != 0 {
		return nil, ErrInvalid
	}
	var filter map[string]json.RawMessage
	if decodeNativeJSON([]byte(request.FilterValue), &filter, 64<<10) != nil || filter == nil {
		return nil, ErrInvalid
	}
	count, e := l.countFilter(ctx, id, db, name, []byte(request.FilterValue))
	if e != nil {
		return nil, e
	}
	count.Label = "原筛选条目数"
	count.ScopeHint = "按请求时的筛选独立实时遍历 COUNT；不是网格快照，也不随后续筛选变化。"
	return &contract.DataFilteredCount{Request: request, Count: *count}, nil
}
func (l *dataLease) countFilter(ctx context.Context, id int64, db, name string, filter []byte) (out *contract.DataCount, err error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	var receipts []Receipt
	defer func() { err = l.readFailure(receipts, err) }()
	c, e := l.s.open(ctx)
	if e != nil {
		return nil, e
	}
	defer c.Close()
	table, e := l.original(ctx, c, &receipts)
	if e != nil {
		return nil, e
	}
	count, e := c.CountItems(ctx, table, filter)
	receipts = append(receipts, count.Receipts...)
	if e != nil {
		return nil, e
	}
	if _, e = l.original(ctx, c, &receipts); e != nil {
		return nil, e
	}
	if count.Value > math.MaxInt64 {
		return nil, ErrBounds
	}
	return &contract.DataCount{Value: int64(count.Value), Label: "全表条目数", ScopeHint: "独立实时遍历 COUNT；不是估算值，也不是当前筛选的计数。", NativeJSON: l.readEvidence(receipts)}, ctx.Err()
}
func (l *dataLease) metadata(ctx context.Context, id int64, db, name string) (out *contract.TableStructure, err error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	var receipts []Receipt
	defer func() { err = l.readFailure(receipts, err) }()
	c, e := l.s.open(ctx)
	if e != nil {
		return nil, e
	}
	defer c.Close()
	table, e := l.original(ctx, c, &receipts)
	if e != nil {
		return nil, e
	}
	return tableStructure(l.object, table), ctx.Err()
}
func (l *dataLease) info(ctx context.Context, id int64, db, name string) (*contract.TableInfo, error) {
	m, e := l.metadata(ctx, id, db, name)
	if e != nil {
		return nil, e
	}
	return &contract.TableInfo{Database: db, Name: name, Kind: m.Kind, Engine: m.Engine, EstimatedRows: m.EstimatedRows}, nil
}
