package schemaagent

import (
	"context"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

// The JDBC list_triggers response has no SQL and labels INSTEAD OF as
// AFTER. Ask the server to deparse each user trigger on the exact relation.
func (s *Session) pgTriggers(ctx context.Context, t *contract.TableStructure) error {
	o := t.Object
	sql := `SELECT tr.tgname::text, pg_catalog.pg_get_triggerdef(tr.oid,false)
 FROM pg_catalog.pg_trigger tr
 JOIN pg_catalog.pg_class c ON c.oid=tr.tgrelid
 JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 WHERE NOT tr.tgisinternal AND n.nspname=` + pgText(o.Schema) + " AND c.relname=" + pgText(o.Name) + " ORDER BY tr.tgname"
	set, err := s.dataQuery(ctx, sql, 10000)
	if err != nil {
		return err
	}
	if len(set.Columns) != 2 {
		return agentbridge.ErrProtocol
	}
	seen := map[string]bool{}
	for _, r := range set.Rows {
		name, source := r[0], r[1]
		if name.Kind != contract.Text || name.Truncated || !sqltext.ValidName(name.Text) || seen[name.Text] || source.Kind != contract.Text || source.Truncated || strings.TrimSpace(source.Text) == "" {
			return agentbridge.ErrProtocol
		}
		seen[name.Text] = true
		t.Definitions = append(t.Definitions, contract.Definition{Kind: "trigger", Name: name.Text, SQL: source.Text})
	}
	return nil
}
