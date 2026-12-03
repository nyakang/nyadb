package dynamodb

import (
	"context"
	"math"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func (s *Session) metadataClient(ctx context.Context) (*Client, context.Context, func(), error) {
	ctx, done, e := s.request(ctx)
	if e != nil {
		return nil, nil, nil, e
	}
	c, e := s.open(ctx)
	if e != nil {
		done()
		return nil, nil, nil, e
	}
	return c, ctx, func() { c.Close(); done() }, nil
}
func (s *Session) Namespaces(ctx context.Context) ([]contract.Namespace, error) {
	_, _, done, e := s.metadataClient(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	// Region is captured connection scope, not a fabricated service database list.
	return []contract.Namespace{{Ref: s.Namespace(""), Label: s.config.Region}}, nil
}
func (s *Session) Browse(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	if e := s.checkNamespace(n); e != nil {
		return nil, e
	}
	c, ctx, done, e := s.metadataClient(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	names, _, e := c.Tables(ctx, 100)
	if e != nil {
		return nil, e
	}
	out := make([]contract.DBObject, len(names))
	for i, name := range names {
		out[i] = contract.DBObject{Ref: n.Object("table", name), Name: name, Kind: "表", Engine: "DynamoDB"}
	}
	return out, nil
}
func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if e := s.checkNamespace(o.Namespace()); e != nil {
		return nil, e
	}
	if o.Kind != "table" {
		return nil, contract.ErrUnsupported
	}
	if !validTableName(o.Name) {
		return nil, ErrInvalid
	}
	c, ctx, done, e := s.metadataClient(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	table, _, e := c.Table(ctx, o.Name)
	if e != nil {
		return nil, e
	}
	return tableStructure(o, table), ctx.Err()
}
func tableStructure(o contract.ObjectRef, table Table) *contract.TableStructure {
	out := &contract.TableStructure{Object: o, Database: o.Catalog, Name: o.Name, Kind: o.Kind, Engine: "DynamoDB", Incarnation: table.NativeID, Definition: string(table.Original)}
	if table.ItemCount <= math.MaxInt64 {
		n := int64(table.ItemCount)
		out.EstimatedRows = &n
	}
	observed := []Key{table.PartitionKey}
	if table.SortKey != nil {
		observed = append(observed, *table.SortKey)
	}
	primary := contract.StructureIndex{Name: "PRIMARY", Type: "HASH/RANGE", Unique: true}
	for i, key := range observed {
		primary.Columns = append(primary.Columns, contract.StructureIndexColumn{Name: key.Name, Position: int64(i + 1)})
	}
	out.Indexes = append(out.Indexes, primary)
	for _, index := range table.Indexes {
		idx := contract.StructureIndex{Name: index.Name, Type: index.Kind + " " + index.Projection, Columns: []contract.StructureIndexColumn{{Name: index.PartitionKey.Name, Position: 1}}}
		observed = append(observed, index.PartitionKey)
		if index.SortKey != nil {
			observed = append(observed, *index.SortKey)
			idx.Columns = append(idx.Columns, contract.StructureIndexColumn{Name: index.SortKey.Name, Position: 2})
		}
		out.Indexes = append(out.Indexes, idx)
	}
	seen := map[string]bool{}
	for _, key := range observed {
		if seen[key.Name] {
			continue
		}
		seen[key.Name] = true
		kind := map[string]contract.CellKind{"S": contract.Text, "N": contract.Decimal, "B": contract.Binary}[key.Type]
		col := contract.StructureColumn{Name: key.Name, Type: key.Type, DataType: key.Type, ValueKind: kind, Nullable: true, Position: int64(len(out.Columns) + 1), Comment: "Native key attribute; item attributes are schemaless"}
		if key.Name == table.PartitionKey.Name || table.SortKey != nil && key.Name == table.SortKey.Name {
			col.Key = "PRI"
			col.Nullable = false
		}
		out.Columns = append(out.Columns, col)
	}
	return out
}
