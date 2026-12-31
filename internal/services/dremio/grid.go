package dremio

import (
	"context"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/jdbcsession"
)

func (s *Session) DataReads() contract.DataReads {
	return jdbcsession.Grid{Session: s.Session, Namespace: s.Namespace, Lookup: s.dataMetadata, Substring: "SUBSTRING"}.DataReads()
}

func (s *Session) dataMetadata(ctx context.Context, id int64, schema, name string) (*contract.TableStructure, error) {
	if id != s.ProfileID() || !validSchema(schema) {
		return nil, connections.ErrInvalid
	}
	return s.structure(ctx, s.Namespace(schema).Object("", name))
}
