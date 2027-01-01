package db2

import (
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

func (s *Session) DataImports() contract.DataImports {
	return agentbridge.GridImports("db2", s.Generation(), s.Namespace, s.DataEdits())
}
