package manticore

import (
	"context"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// OpenSession consumes the public native profile and its separate credential.
func OpenSession(ctx context.Context, p connections.Profile, password string) (contract.Session, error) {
	if ctx == nil || p.ID <= 0 || p.Kind != connections.ManticoreSearch {
		return nil, connections.ErrInvalid
	}
	cfg, err := connections.ManticoreProfileConfig(p)
	if err != nil {
		return nil, err
	}
	s, err := Open(ctx, p.ID, cfg, password)
	if err != nil {
		return nil, err
	}
	return &publicSession{Session: s}, nil
}

// Public identity and feature declarations do not change native execution or
// its immutable document proofs. Public generations remain owned by dbruntime.
type publicSession struct{ *Session }

func (s *publicSession) Capabilities() contract.Capabilities {
	d, _ := connections.Describe(connections.ManticoreSearch)
	return d.Capabilities
}
func (s *publicSession) Namespace(label string) contract.NamespaceRef {
	if label == "" {
		label = "Manticore"
	}
	return s.Session.Namespace(label)
}
func (s *publicSession) Browse(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	objects, err := s.Session.Browse(ctx, n)
	for i := range objects {
		objects[i].Ref.Kind = strings.ToLower(objects[i].Ref.Kind)
	}
	return objects, err
}
