package schemaagent

import (
	"context"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

// Caché may permit an unauthenticated connection and may treat double
// quotes as strings. Check the effective user, namespace and quoting on
// each physical session before using delimited identifiers.
func cacheSessionSQL(user string) string {
	return `SELECT TOP 1 CASE WHEN $ZVERSION LIKE 'Cache for %' AND UPPER($USERNAME)=UPPER(` + literal(user) + `)
 AND "TABLE_SCHEMA"='INFORMATION_SCHEMA' THEN $NAMESPACE END AS NS,$ZVERSION AS VS
 FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA='INFORMATION_SCHEMA'`
}

func (s *Session) cacheColumns(ctx context.Context, t *contract.TableStructure) error {
	// The agent omits identity flags on 2018.1.5. Check exact column order
	// and generation before trusting a declared primary key for editing.
	sql := `SELECT COLUMN_NAME,IS_IDENTITY,AUTO_INCREMENT,IS_GENERATED,IS_UPDATABLE
 FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA=` + literal(t.Object.Schema) + " AND TABLE_NAME=" + literal(t.Name) + " ORDER BY ORDINAL_POSITION"
	set, err := s.dataQuery(ctx, sql, len(t.Columns))
	if err != nil {
		return err
	}
	if len(set.Columns) != 5 || len(set.Rows) != len(t.Columns) {
		return agentbridge.ErrProtocol
	}
	for i, row := range set.Rows {
		c := &t.Columns[i]
		if row[0].Text != c.Name {
			return agentbridge.ErrProtocol
		}
		c.DataType = strings.ToUpper(c.DataType)
		if row[1].Text == "YES" || row[2].Text == "YES" {
			c.Generated = true
			c.Extra = "identity"
		}
		if row[1].Text != "NO" || row[2].Text != "NO" || row[3].Text != "NO" || row[4].Text != "YES" {
			c.Generated = true
		}
	}
	return nil
}

// Names and SQL constraint names survive DROP/CREATE. The backing class
// timestamps distinguish incarnations. Without dictionary access the grid
// stays readable and the writer refuses to dispatch.
func (s *Session) cacheEditScope(ctx context.Context, t *contract.TableStructure, key string, m *agentbridge.GridMutation) (string, error) {
	sql := `SELECT d.TimeCreated,k.COLUMN_NAME,d.TimeChanged FROM INFORMATION_SCHEMA.TABLES t
 JOIN %Dictionary.CompiledClass d ON t.CLASSNAME=d.Name
 JOIN INFORMATION_SCHEMA.KEY_COLUMN_USAGE k ON t.TABLE_SCHEMA=k.TABLE_SCHEMA AND t.TABLE_NAME=k.TABLE_NAME
 WHERE t.TABLE_TYPE='BASE TABLE' AND k.CONSTRAINT_TYPE='PRIMARY KEY'
 AND t.TABLE_SCHEMA=` + literal(t.Object.Schema) + " AND t.TABLE_NAME=" + literal(t.Name)
	set, err := s.dataQuery(ctx, sql, 513)
	if err != nil {
		if missingCatalogAccess(ctx, err) {
			return "", nil
		}
		return "", err
	}
	if len(set.Columns) != 3 || len(set.Rows) != 1 || set.Rows[0][1].Text != key {
		return "", nil
	}
	row := set.Rows[0]
	for _, v := range []contract.Cell{row[0], row[2]} {
		if v.Kind != contract.Text || v.Text == "" || v.Truncated {
			return "", nil
		}
	}
	if m != nil {
		m.Guard = "EXISTS (" + sql + " AND d.TimeCreated=" + literal(row[0].Text) + " AND d.TimeChanged=" + literal(row[2].Text) + " AND k.COLUMN_NAME=" + literal(key) + ")"
	}
	return scopeDigest(s.owner, t, set.Rows)
}
