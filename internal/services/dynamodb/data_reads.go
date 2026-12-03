package dynamodb

import (
	"context"
	"math"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func (l *dataLease) count(ctx context.Context, id int64, db, name string) (out *contract.DataCount, err error) {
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
	count, e := c.CountItems(ctx, table, nil)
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
	return &contract.DataCount{Value: int64(count.Value), Label: "Whole-table items", ScopeHint: "Independent live COUNT traversal; not an estimate or a count of the displayed filter.", NativeJSON: l.readEvidence(receipts)}, ctx.Err()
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
