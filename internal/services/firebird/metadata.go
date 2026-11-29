package firebird

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) check(n contract.NamespaceRef) error {
	if n != s.Namespace("") {
		return connections.ErrInvalid
	}
	if !s.Alive() {
		return contract.ErrRevoked
	}
	return nil
}
func (s *Session) native(ctx context.Context, original *ManagedSession, method string, params any, out any) error {
	r, err := original.Call(ctx, method, params)
	s.observed(method, r)
	if err != nil {
		return err
	}
	if !r.ExecutorAcknowledged || len(r.Result) > 8<<20 || string(r.Result) == "null" || json.Unmarshal(r.Result, out) != nil {
		return contract.ErrUnsupported
	}
	return nil
}
func (s *Session) Namespaces(ctx context.Context) (out []contract.Namespace, err error) {
	err = s.withMetadata(ctx, func(child context.Context, original *ManagedSession) error {
		var databases []struct {
			Name string `json:"name"`
		}
		if e := s.native(child, original, "list_databases", nil, &databases); e != nil {
			return e
		}
		if len(databases) != 1 || databases[0].Name != s.config.Database {
			return contract.ErrUnsupported
		}
		out = []contract.Namespace{{Ref: s.Namespace(""), Label: s.config.Database}}
		return nil
	})
	return
}
func (s *Session) Browse(ctx context.Context, n contract.NamespaceRef) (out []contract.DBObject, err error) {
	if err = s.check(n); err != nil {
		return
	}
	err = s.withMetadata(ctx, func(child context.Context, original *ManagedSession) error {
		out, err = s.browse(child, original, n)
		return err
	})
	return
}

func (s *Session) browse(ctx context.Context, original *ManagedSession, n contract.NamespaceRef) ([]contract.DBObject, error) {
	if original == nil || original.owner != s.process || !original.readSnapshot {
		return nil, connections.ErrInvalid
	}
	if err := s.check(n); err != nil {
		return nil, err
	}
	out, err := s.sequences(ctx, original, n)
	if err != nil {
		return nil, err
	}
	objects, err := s.catalogObjects(ctx, original, n)
	if err != nil {
		return nil, err
	}
	out = append(out, objects...)
	seen := map[contract.ObjectRef]bool{}
	for _, object := range out {
		if seen[object.Ref] {
			return nil, contract.ErrUnsupported
		}
		seen[object.Ref] = true
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Ref.Kind < out[j].Ref.Kind
	})
	return out, nil
}

func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (out *contract.TableStructure, err error) {
	if err = s.check(o.Namespace()); err != nil {
		return
	}
	if !sqltext.ValidName(o.Name) || o.Kind != "table" && o.Kind != "view" {
		return nil, connections.ErrInvalid
	}
	err = s.withMetadata(ctx, func(child context.Context, original *ManagedSession) error {
		out, err = s.structure(child, original, o)
		return err
	})
	return
}

var _ contract.MetadataProvider = (*Session)(nil)
