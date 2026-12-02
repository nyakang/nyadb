package weaviate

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
	c, close, e := l.client(ctx)
	if e != nil {
		return nil, e
	}
	defer close()
	_, metadata, e := l.original(c, ctx)
	if e != nil {
		return nil, e
	}
	body, _ := json.Marshal(map[string]string{"query": "{ Aggregate { " + name + " { meta { count } } } }"})
	receipt, e := c.Do(ctx, Request{Method: "POST", Path: "/v1/graphql", Body: body})
	if e != nil {
		return nil, e
	}
	var v struct {
		Data struct {
			Aggregate map[string][]struct {
				Meta struct {
					Count *int64 `json:"count"`
				} `json:"meta"`
			} `json:"Aggregate"`
		} `json:"data"`
	}
	if decode(receipt.Body, &v) != nil || len(v.Data.Aggregate[name]) != 1 || v.Data.Aggregate[name][0].Meta.Count == nil || *v.Data.Aggregate[name][0].Meta.Count < 0 {
		return nil, ErrProtocol
	}
	raw, _ := json.Marshal(struct {
		Object          contract.ObjectRef
		Metadata, Count Receipt
	}{l.object, metadata, receipt})
	return &contract.DataCount{Value: *v.Data.Aggregate[name][0].Meta.Count, Label: "集合记录数", Warning: "实时分页可能重复或遗漏记录；集合计数独立读取。", NativeJSON: string(raw)}, ctx.Err()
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
	c, close, e := l.client(ctx)
	if e != nil {
		return nil, e
	}
	defer close()
	_, r, e := l.original(c, ctx)
	if e != nil {
		return nil, e
	}
	return &contract.TableStructure{Object: l.object, Database: db, Name: name, Kind: "collection", Engine: "Weaviate", Columns: dataColumns(), Definition: string(r.Body)}, ctx.Err()
}
func (l *dataLease) info(ctx context.Context, id int64, db, name string) (*contract.TableInfo, error) {
	m, e := l.metadata(ctx, id, db, name)
	if e != nil {
		return nil, e
	}
	return &contract.TableInfo{Database: db, Name: name, Kind: m.Kind, Engine: m.Engine}, nil
}
