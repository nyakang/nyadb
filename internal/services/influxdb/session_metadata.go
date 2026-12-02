package influxdb

import (
	"context"
	"github.com/nyakang/nyadb/internal/db/contract"
	"strings"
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
	var names []string
	if s.language == InfluxQL {
		result, _, err := c.InfluxQL(ctx, "", "SHOW DATABASES")
		if err != nil {
			return nil, err
		}
		names, e = stringColumn(result, "name")
	} else {
		dbs, _, err := c.Databases(ctx)
		if err != nil {
			return nil, err
		}
		for _, db := range dbs {
			names = append(names, db.Name)
		}
	}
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
	if !validIdentity(n.Catalog) {
		return nil, ErrInvalid
	}
	if e := s.checkNamespace(n); e != nil {
		return nil, e
	}
	c, ctx, done, e := s.metadataClient(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	var names []string
	if s.language == InfluxQL {
		result, _, err := c.InfluxQL(ctx, n.Catalog, "SHOW MEASUREMENTS")
		if err != nil {
			return nil, err
		}
		names, e = stringColumn(result, "name")
	} else {
		names, _, e = c.Measurements(ctx, n.Catalog)
	}
	if e != nil {
		return nil, e
	}
	if len(names) > 4096 {
		return nil, ErrBounds
	}
	out := make([]contract.DBObject, len(names))
	for i, name := range names {
		out[i] = contract.DBObject{Ref: n.Object("table", name), Name: name, Kind: "表", Engine: "InfluxDB"}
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
	if !validIdentity(o.Name) || !validIdentity(o.Catalog) {
		return nil, ErrInvalid
	}
	c, ctx, done, e := s.metadataClient(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	columns, _, e := c.columns(ctx, o.Catalog, o.Name, s.language == Flux)
	if e != nil {
		return nil, e
	}
	if len(columns) > 256 {
		return nil, ErrBounds
	}
	out := &contract.TableStructure{Object: o, Database: o.Catalog, Name: o.Name, Kind: "table", Engine: "InfluxDB"}
	for i, col := range columns {
		out.Columns = append(out.Columns, contract.StructureColumn{Name: col.Name, Type: strings.Join(col.Types, " / "), DataType: strings.Join(col.Types, " / "), Position: int64(i + 1), Nullable: col.Role != "time", Extra: "influxdb:" + col.Role})
	}
	return out, nil
}
