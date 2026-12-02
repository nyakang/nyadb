package influxdb

import (
	"context"
	"reflect"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// COUNT(*) counts non-null fields independently. Count native typed row
// identities instead; no field cast values are used as a point count.
func (l *dataLease) count(ctx context.Context, id int64, db, name string) (count *contract.DataCount, err error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	db = l.object.Catalog
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	c, e := l.s.open(ctx)
	if e != nil {
		return nil, e
	}
	defer c.Close()
	trace := &dataReadReceipt{Object: l.object, Language: InfluxQL, Strategy: "live_typed_identity_scan"}
	defer func() {
		if err != nil {
			err = &DataReadError{NativeJSON: trace.json(), Err: err}
		}
	}()
	native, receipts, e := c.columns(ctx, db, name, false)
	if e2 := trace.append(&trace.Metadata, receipts...); e2 != nil {
		return nil, e2
	}
	if e != nil {
		return nil, e
	}
	plan, e := planData(native)
	if e != nil {
		return nil, e
	}
	total := int64(0)
	for {
		if e = ctx.Err(); e != nil {
			return nil, e
		}
		if total >= 1000000 {
			return nil, ErrBounds
		}
		result, receipt, e := c.influxQL(ctx, db, plan.query(name, "", "ASC", true, 500, total), true)
		if e2 := trace.append(&trace.Queries, receipt); e2 != nil {
			return nil, e2
		}
		if e != nil {
			return nil, e
		}
		rows, e := decodeDataPoints(result, plan, true, name)
		if e != nil {
			return nil, e
		}
		if len(rows) > 500 {
			return nil, ErrProtocol
		}
		total += int64(len(rows))
		if len(rows) < 500 {
			break
		}
	}
	verified, receipts, e := c.columns(ctx, db, name, false)
	if e2 := trace.append(&trace.VerifiedMetadata, receipts...); e2 != nil {
		return nil, e2
	}
	if e != nil {
		return nil, e
	}
	if !reflect.DeepEqual(native, verified) {
		return nil, contract.ErrDataConflict
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	trace.Complete = true
	return &contract.DataCount{Value: total, Label: "实时扫描行数", ScopeHint: "分批扫描当前数据；并发写入可能影响结果，计数可能与页面不同。", NativeJSON: trace.json()}, nil
}
func (l *dataLease) metadata(ctx context.Context, id int64, db, name string) (*contract.TableStructure, error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	db = l.object.Catalog
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	return l.s.TableMetadata(ctx, l.object)
}
func (l *dataLease) info(ctx context.Context, id int64, db, name string) (*contract.TableInfo, error) {
	m, e := l.metadata(ctx, id, db, name)
	if e != nil {
		return nil, e
	}
	return &contract.TableInfo{Database: db, Name: name, Kind: m.Kind, Engine: m.Engine}, nil
}
