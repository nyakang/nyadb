package milvus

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
	// Configured fallback names are candidates, not complete native observations.
	// PartialMetadataError is intentionally not used for transport/partial reads.
	if e != nil {
		return nil, e
	}
	if !names.Complete {
		return nil, ErrProtocol
	}
	out := make([]contract.Namespace, len(names.Names))
	for i, name := range names.Names {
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
	names, _, e := c.Collections(ctx, n.Catalog)
	if e != nil {
		return nil, e
	}
	out := make([]contract.DBObject, len(names))
	for i, name := range names {
		out[i] = contract.DBObject{Ref: n.Object("collection", name), Name: name, Kind: "集合", Engine: "Milvus"}
	}
	return out, nil
}
func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if e := s.checkNamespace(o.Namespace()); e != nil {
		return nil, e
	}
	if o.Kind != "collection" && o.Kind != "table" {
		return nil, contract.ErrUnsupported
	}
	if !validName(o.Name) {
		return nil, ErrInvalid
	}
	c, ctx, done, e := s.metadataClient(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	collection, _, e := c.Collection(ctx, o.Catalog, o.Name)
	if e != nil {
		return nil, e
	}
	out := &contract.TableStructure{Object: o, Database: o.Catalog, Name: o.Name, Kind: o.Kind, Engine: "Milvus", Incarnation: collection.NativeID, Definition: string(collection.Schema)}
	names := make([]string, len(collection.Fields))
	for i, f := range collection.Fields {
		names[i] = f.Name
	}
	out.Columns = dataColumns(collection, names)
	return out, nil
}
