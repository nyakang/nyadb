package schemaagent

import (
	"context"
	"encoding/hex"
	"io"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// GBase 8a uses the DBX schema argument for the database selected by USE.
// Keep the canonical identity catalog-only in the workbench.
func (s *Session) qualifier(n contract.NamespaceRef) string {
	if s.desc.Kind == connections.GBase8a {
		return n.Catalog
	}
	return n.Schema
}

func (s *Session) gbaseDatabases(ctx context.Context) ([]contract.Namespace, error) {
	var databases []struct{ Name string }
	if err := s.read(ctx, "list_databases", map[string]string{}, &databases); err != nil {
		return nil, err
	}
	var out []contract.Namespace
	seen := map[string]bool{}
	for _, db := range databases {
		name := db.Name
		if !sqltext.ValidName(name) || seen[name] {
			return nil, agentbridge.ErrProtocol
		}
		seen[name] = true
		switch strings.ToLower(name) {
		case "information_schema", "performance_schema", "gclusterdb", "gctmpdb":
			if name != s.catalog {
				continue
			}
		}
		out = append(out, contract.Namespace{Ref: s.Namespace(name), Label: name})
	}
	if !seen[s.catalog] {
		return nil, connections.ErrInvalid
	}
	return out, nil
}

func gbaseText(value string) string {
	return "CONVERT(UNHEX('" + hex.EncodeToString([]byte(value)) + "') USING utf8)"
}

func (s *Session) gbaseColumns(ctx context.Context, t *contract.TableStructure) error {
	// Compare with the exact object before associating JDBC pattern results.
	query := "SELECT COLUMN_NAME, IS_NULLABLE FROM information_schema.columns WHERE TABLE_SCHEMA=" + gbaseText(t.Database) + " AND TABLE_NAME=" + gbaseText(t.Name) + " ORDER BY ORDINAL_POSITION"
	set, err := s.dataQuery(ctx, query, len(t.Columns))
	if err != nil {
		return err
	}
	if len(set.Columns) != 2 || len(set.Rows) != len(t.Columns) {
		return agentbridge.ErrProtocol
	}
	for i, r := range set.Rows {
		if r[0].Text != t.Columns[i].Name || r[1].Text != "YES" && r[1].Text != "NO" {
			return agentbridge.ErrProtocol
		}
		t.Columns[i].Nullable = r[1].Text == "YES"
	}
	return nil
}

// GBase 8a interprets backslash escapes and # comments. Parse all statements
// before dispatch, including for scripts containing quoted semicolons.
func splitGBase8a(source string) ([]string, error) {
	scanner := sqltext.NewScriptScanner(strings.NewReader(source))
	var parts []string
	for {
		statement, err := scanner.Next()
		if err == io.EOF {
			return parts, nil
		}
		if err != nil {
			return nil, err
		}
		parts = append(parts, statement)
	}
}
