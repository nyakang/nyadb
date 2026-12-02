package chromadb

import (
	"context"
	"github.com/nyakang/nyadb/internal/db/contract"
)

const metadataLimit = 4096

func (s *Session) metadataClient(ctx context.Context) (*Client, context.Context, func(), error) {
	ctx, done, err := s.request(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	client, err := s.open(ctx)
	if err != nil {
		done()
		return nil, nil, nil, err
	}
	return client, ctx, func() { client.Close(); done() }, nil
}
func (s *Session) Namespaces(ctx context.Context) ([]contract.Namespace, error) {
	_, _, done, err := s.metadataClient(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	return []contract.Namespace{{Ref: s.Namespace(), Label: s.config.Database}}, nil
}

// allCollections is a bounded native offset traversal, not a stable snapshot.
// Duplicates caused by concurrent shifts are rejected, never merged silently.
func allCollections(ctx context.Context, c *Client) ([]Collection, error) {
	out := []Collection{}
	ids, names := map[string]bool{}, map[string]bool{}
	for offset := 0; ; offset += 256 {
		rows, _, err := c.Collections(ctx, offset, 256)
		if err != nil {
			return nil, err
		}
		for _, v := range rows {
			if ids[v.ID] || names[v.Name] {
				return nil, ErrIdentity
			}
			ids[v.ID] = true
			names[v.Name] = true
			out = append(out, v)
		}
		if len(out) > metadataLimit {
			return nil, ErrBounds
		}
		if len(rows) < 256 {
			return out, nil
		}
	}
}
func (s *Session) Browse(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	if err := s.checkNamespace(n); err != nil {
		return nil, err
	}
	c, ctx, done, err := s.metadataClient(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	rows, err := allCollections(ctx, c)
	if err != nil {
		return nil, err
	}
	out := make([]contract.DBObject, 0, len(rows))
	for _, v := range rows {
		out = append(out, contract.DBObject{Ref: n.Object("collection", v.ID), Name: v.Name, Kind: "collection", Engine: "ChromaDB", Definition: string(v.Original)})
	}
	return out, nil
}
func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if err := s.checkNamespace(o.Namespace()); err != nil {
		return nil, err
	}
	if o.Kind != "collection" || !validUUID(o.Name) {
		return nil, contract.ErrUnsupported
	}
	c, ctx, done, err := s.metadataClient(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	rows, err := allCollections(ctx, c)
	if err != nil {
		return nil, err
	}
	for _, v := range rows {
		if v.ID != o.Name {
			continue
		}
		actual, receipt, err := c.Collection(ctx, v.Name)
		if err != nil {
			return nil, err
		}
		if actual.ID != o.Name {
			return nil, ErrIdentity
		}
		return &contract.TableStructure{Object: o, Incarnation: actual.ID, Database: s.config.Database, Name: actual.Name, Kind: "collection", Engine: "ChromaDB", Definition: string(receipt.Body), Definitions: []contract.Definition{{Name: actual.Name, Kind: "collection", SQL: string(receipt.Body)}}}, nil
	}
	return nil, ErrIdentity
}
