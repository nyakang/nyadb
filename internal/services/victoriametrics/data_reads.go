package victoriametrics

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func (l *dataLease) count(ctx context.Context, id int64, db, name string) (*contract.DataCount, error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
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
	query, e := c.MetricRangeQuery(name)
	if e != nil {
		return nil, e
	}
	result, receipt, e := c.Query(ctx, Query{Expression: "sum(count_over_time(" + query + "))"})
	if e != nil {
		return nil, e
	}
	var count int64
	if len(result.Rows) > 1 {
		return nil, ErrProtocol
	}
	if len(result.Rows) == 1 {
		if len(result.Rows[0]) < 2 {
			return nil, ErrProtocol
		}
		value, ok := result.Rows[0][1].(string)
		if !ok {
			return nil, ErrProtocol
		}
		count, e = strconv.ParseInt(value, 10, 64)
		if e != nil || count < 0 {
			return nil, ErrProtocol
		}
	}
	raw, _ := json.Marshal(struct {
		Object contract.ObjectRef
		Count  Receipt
	}{l.object, receipt})
	return &contract.DataCount{Value: count, Label: "回看窗口样本数", Warning: "样本计数独立读取；可能与页面响应不同。", NativeJSON: string(raw)}, ctx.Err()
}
func (l *dataLease) metadata(ctx context.Context, id int64, db, name string) (*contract.TableStructure, error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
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
