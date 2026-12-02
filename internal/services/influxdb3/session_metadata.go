package influxdb3

import (
	"context"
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
	c, ctx, done, e := s.metadataClient(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	names, _, e := c.Databases(ctx)
	if e != nil {
		return nil, e
	}
	if len(names) > 4096 {
		return nil, ErrBounds
	}
	out := make([]contract.Namespace, len(names))
	for i, name := range names {
		out[i] = contract.Namespace{Ref: s.Namespace(name), Label: name}
	}
	return out, nil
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
	tables, _, e := c.Tables(ctx, n.Catalog)
	if e != nil {
		return nil, e
	}
	if len(tables) > 4096 {
		return nil, ErrBounds
	}
	out := make([]contract.DBObject, len(tables))
	for i, table := range tables {
		out[i] = contract.DBObject{Ref: n.Object("table", table.Name), Name: table.Name, Kind: "表", Engine: "InfluxDB3"}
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
	if !validIdentity(o.Name) {
		return nil, ErrInvalid
	}
	c, ctx, done, e := s.metadataClient(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	native, _, e := c.Columns(ctx, o.Catalog, o.Name)
	if e != nil {
		return nil, e
	}
	if len(native) > 256 {
		return nil, ErrBounds
	}
	columns := make([]contract.StructureColumn, len(native))
	for i, col := range native {
		kind := contract.Text
		switch col.DataType {
		case "Boolean":
			kind = contract.Boolean
		case "Int8", "Int16", "Int32", "Int64", "UInt8", "UInt16", "UInt32", "UInt64":
			kind = contract.Integer
		case "Float16", "Float32", "Float64":
			kind = contract.Decimal
		}
		columns[i] = contract.StructureColumn{Name: col.Name, Type: col.DataType, DataType: col.DataType, ValueKind: kind, Nullable: col.Nullable, Position: int64(i + 1)}
	}
	return &contract.TableStructure{Object: o, Database: o.Catalog, Name: o.Name, Kind: "table", Engine: "InfluxDB3", Columns: columns}, nil
}
