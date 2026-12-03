package milvus

import (
	"context"
	"encoding/json"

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
	c, closeClient, e := l.client(ctx)
	if e != nil {
		return nil, e
	}
	defer closeClient()
	_, metadata, e := l.original(c, ctx)
	if e != nil {
		return nil, e
	}
	receipt, e := c.native(ctx, "entities/query", map[string]any{"dbName": l.object.Catalog, "collectionName": name, "filter": "", "outputFields": []string{"count(*)"}, "consistencyLevel": "Strong"})
	if e != nil {
		return nil, e
	}
	body, e := envelope(receipt.Body)
	if e != nil {
		return nil, e
	}
	var rows []map[string]json.Number
	if decode(body["data"], &rows) != nil || len(rows) != 1 {
		return nil, ErrProtocol
	}
	count, e := rows[0]["count(*)"].Int64()
	if e != nil || count < 0 {
		return nil, ErrProtocol
	}
	_, after, e := l.original(c, ctx)
	if e != nil {
		return nil, e
	}
	raw, _ := json.Marshal(struct {
		Object               contract.ObjectRef
		Before, Count, After Receipt
	}{l.object, metadata, receipt, after})
	return &contract.DataCount{Value: count, Label: "集合记录数", ScopeHint: "实时分页可能重复或遗漏记录；集合计数独立读取。", NativeJSON: string(raw)}, ctx.Err()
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
	c, closeClient, e := l.client(ctx)
	if e != nil {
		return nil, e
	}
	defer closeClient()
	collection, _, e := l.original(c, ctx)
	if e != nil {
		return nil, e
	}
	names := make([]string, len(collection.Fields))
	for i, f := range collection.Fields {
		names[i] = f.Name
	}
	return &contract.TableStructure{Object: l.object, Database: db, Name: name, Kind: l.object.Kind, Engine: "Milvus", Incarnation: collection.NativeID, Definition: string(collection.Schema), Columns: dataColumns(collection, names)}, ctx.Err()
}
func (l *dataLease) info(ctx context.Context, id int64, db, name string) (*contract.TableInfo, error) {
	m, e := l.metadata(ctx, id, db, name)
	if e != nil {
		return nil, e
	}
	return &contract.TableInfo{Database: db, Name: name, Kind: m.Kind, Engine: m.Engine}, nil
}
