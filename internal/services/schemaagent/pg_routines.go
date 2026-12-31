package schemaagent

import (
	"context"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// DBX get_object_source takes only a routine name and returns the first
// matching OID. Fetch each definition and its input signature together so
// overloads never share a navigation node or a read-only document.
func (s *Session) pgRoutines(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	definition := "pg_catalog.pg_get_functiondef(p.oid)"
	filter := ""
	if s.desc.Kind == connections.Vastbase || s.desc.Kind == connections.GBase8c {
		// These engines return a record and store package members in
		// pg_proc. A standalone signature cannot identify a package member.
		definition = "(" + definition + ").definition"
		filter = " AND NOT p.propackage"
	}
	sql := `SELECT pg_catalog.quote_ident(p.proname)||'('||pg_catalog.oidvectortypes(p.proargtypes)||')',
 p.prokind::text,` + definition + `
 FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace ns ON ns.oid=p.pronamespace
 WHERE p.prokind IN ('f','p')` + filter + ` AND pg_catalog.has_function_privilege(p.oid,'EXECUTE')
 AND ns.nspname=` + pgText(n.Schema) + " ORDER BY 1,2"
	set, err := s.dataQuery(ctx, sql, 10000)
	if err != nil {
		return nil, err
	}
	if len(set.Columns) != 3 {
		return nil, agentbridge.ErrProtocol
	}
	seen := map[contract.ObjectRef]bool{}
	out := make([]contract.DBObject, 0, len(set.Rows))
	for _, r := range set.Rows {
		for _, v := range r {
			if v.Kind != contract.Text || v.Truncated || v.Text == "" {
				return nil, agentbridge.ErrProtocol
			}
		}
		name := r[0].Text
		if !sqltext.ValidName(name) {
			return nil, agentbridge.ErrProtocol
		}
		kind, label := "function", "函数"
		if r[1].Text == "p" {
			kind, label = "procedure", "存储过程"
		} else if r[1].Text != "f" {
			return nil, agentbridge.ErrProtocol
		}
		ref := n.Object(kind, name)
		if seen[ref] {
			return nil, agentbridge.ErrProtocol
		}
		seen[ref] = true
		out = append(out, contract.DBObject{Ref: ref, Name: name, Kind: label, Engine: s.desc.Label, Definition: r[2].Text})
	}
	return out, nil
}
