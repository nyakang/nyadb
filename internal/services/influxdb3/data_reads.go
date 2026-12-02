package influxdb3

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
	query := "SELECT COUNT(*) AS \"_nyadb_count\" FROM " + quoteIdentifier(l.object.Schema) + "." + quoteIdentifier(name)
	rows, receipt, e := c.Query(ctx, db, query)
	if e != nil {
		return nil, e
	}
	if len(rows) != 1 || len(rows[0]) != 1 {
		return nil, ErrProtocol
	}
	rawCount, ok := rows[0].Get("_nyadb_count")
	if !ok {
		return nil, ErrProtocol
	}
	count, e := strconv.ParseInt(string(rawCount), 10, 64)
	if e != nil || count < 0 {
		return nil, ErrProtocol
	}

	raw, _ := json.Marshal(struct {
		Object contract.ObjectRef
		Count  Receipt
	}{l.object, receipt})
	return &contract.DataCount{Value: count, Label: "行数", Warning: "计数独立读取；可能与页面响应不同。", NativeJSON: string(raw)}, ctx.Err()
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
