package access

import (
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

func (s *Session) DataImports() contract.DataImports {
	return agentbridge.GridImports("access", s.Generation(), s.Namespace, s.DataEdits())
}
