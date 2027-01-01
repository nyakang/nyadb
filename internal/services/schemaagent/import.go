package schemaagent

import (
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) DataImports() contract.DataImports {
	if s.desc.Kind != connections.HighGo && s.desc.Kind != connections.YashanDB {
		return contract.DataImports{}
	}
	return agentbridge.GridImports(string(s.desc.Kind), s.Generation(), s.Namespace, s.DataEdits())
}
