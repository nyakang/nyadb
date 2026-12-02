package chromadb

import (
	"bytes"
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
	receipt, e := c.Do(ctx, Request{Method: "GET", Path: l.path() + "/count"})
	if e != nil {
		return nil, e
	}
	var count int64
	if bytes.Equal(bytes.TrimSpace(receipt.Body), []byte("null")) || decode(receipt.Body, &count) != nil || count < 0 {
		return nil, ErrProtocol
	}
	raw, _ := json.Marshal(struct {
		Object          contract.ObjectRef
		Metadata, Count Receipt
	}{l.object, metadata, receipt})
	return &contract.DataCount{Value: count, Label: "集合记录数", Warning: "分页与过滤结果是实时观察；集合计数独立读取，不包含当前过滤条件。", NativeJSON: string(raw)}, ctx.Err()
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
	actual, receipt, e := l.original(c, ctx)
	if e != nil {
		return nil, e
	}
	return &contract.TableStructure{Object: l.object, Incarnation: actual.ID, Database: db, Name: name, Kind: "collection", Engine: "ChromaDB", Columns: dataColumns(), Definition: string(receipt.Body)}, ctx.Err()
}
func (l *dataLease) info(ctx context.Context, id int64, db, name string) (*contract.TableInfo, error) {
	metadata, e := l.metadata(ctx, id, db, name)
	if e != nil {
		return nil, e
	}
	return &contract.TableInfo{Database: db, Name: name, Kind: metadata.Kind, Engine: metadata.Engine}, nil
}
