package schemaagent

import (
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) DataImports() contract.DataImports {
	if s.desc.Kind != connections.HighGo {
		return contract.DataImports{}
	}
	return agentbridge.GridImports("highgo", s.Generation(), s.Namespace, s.DataEdits())
}
