package weaviate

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
	_, _, done, e := s.metadataClient(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	return []contract.Namespace{{Ref: s.namespace(), Label: "Weaviate"}}, nil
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
	rows, _, e := c.Collections(ctx)
	if e != nil {
		return nil, e
	}
	if len(rows) > 4096 {
		return nil, ErrBounds
	}
	result := make([]contract.DBObject, len(rows))
	for i, row := range rows {
		result[i] = contract.DBObject{Ref: n.Object("collection", row.Name), Name: row.Name, Kind: "集合", Engine: "Weaviate", Definition: string(row.Schema)}
	}
	return result, nil
}
func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if e := s.checkNamespace(o.Namespace()); e != nil {
		return nil, e
	}
	if o.Kind != "collection" || !validClass(o.Name) {
		return nil, contract.ErrUnsupported
	}
	c, ctx, done, e := s.metadataClient(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	row, receipt, e := c.Collection(ctx, o.Name)
	if e != nil {
		return nil, e
	}
	// Leave Incarnation empty: identical same-name recreation cannot be detected
	// from Weaviate's public schema. This is a current read-only observation.
	return &contract.TableStructure{Object: o, Name: row.Name, Kind: "collection", Engine: "Weaviate", Definition: string(receipt.Body), Definitions: []contract.Definition{{Name: row.Name, Kind: "collection", SQL: string(receipt.Body)}}}, nil
}
