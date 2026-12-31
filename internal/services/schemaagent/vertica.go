package schemaagent

import (
	"context"
	"strconv"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

// JDBC reports declared primary keys even when Vertica does not enforce
// them. Only enabled constraints can supply an order or a row identity.
func (s *Session) verticaColumns(ctx context.Context, t *contract.TableStructure) error {
	o := t.Object
	filter := " WHERE c.table_schema=" + literal(o.Schema) + " AND c.table_name=" + literal(o.Name) + " ORDER BY c.ordinal_position"
	sql := `SELECT c.column_name,c.is_nullable,c.is_identity,c.column_default,c.column_set_using,
 CASE WHEN p.is_enabled THEN 1 ELSE 0 END
 FROM v_catalog.columns c LEFT JOIN v_catalog.primary_keys p ON p.table_schema=c.table_schema
 AND p.table_name=c.table_name AND p.column_name=c.column_name` + filter
	if o.Kind == "view" {
		// The view catalog does not expose nullability. Treat values as nullable.
		sql = "SELECT c.column_name,TRUE,FALSE,'','',0 FROM v_catalog.view_columns c" + filter
	}
	set, err := s.dataQuery(ctx, sql, len(t.Columns))
	if err != nil {
		return err
	}
	if len(set.Columns) != 6 || len(set.Rows) != len(t.Columns) {
		return agentbridge.ErrProtocol
	}
	for i, r := range set.Rows {
		c := &t.Columns[i]
		if r[0].Text != c.Name || r[1].Kind != contract.Boolean || r[2].Kind != contract.Boolean || r[5].Kind != contract.Integer {
			return agentbridge.ErrProtocol
		}
		c.Nullable = r[1].Text == "true"
		c.Generated = r[2].Text == "true" || r[4].Text != ""
		c.Key = ""
		if r[5].Text == "1" {
			c.Key = "PRI"
		}
		c.Default = nil
		if r[3].Text != "" {
			v := r[3].Text
			c.Default = &v
		}
		switch strings.ToUpper(c.DataType) {
		case "INTEGER":
			c.DataType = "BIGINT" // Vertica INTEGER is signed 64-bit.
		case "VARCHAR":
			c.DataType = "VARCHAR"
		case "NUMERIC":
			c.DataType = "NUMERIC"
		}
	}
	return nil
}

func (s *Session) verticaDefinition(ctx context.Context, t *contract.TableStructure) error {
	// Vertica projections are not ordinary indexes. Keep their server DDL
	// together with the constraint state omitted from the JDBC reconstruction.
	target := quote(t.Object.Schema) + "." + quote(t.Object.Name)
	set, err := s.dataQuery(ctx, "SELECT EXPORT_OBJECTS('',"+literal(target)+",false)", 1)
	if err != nil {
		return err
	}
	if len(set.Columns) != 1 || len(set.Rows) != 1 || set.Rows[0][0].Kind != contract.Text || set.Rows[0][0].Truncated || set.Rows[0][0].Text == "" {
		return agentbridge.ErrProtocol
	}
	t.Definition = set.Rows[0][0].Text
	return nil
}

func verticaKeySQL(o contract.ObjectRef) string {
	return `SELECT t.table_id,p.column_name,p.constraint_id
 FROM v_catalog.tables t JOIN v_catalog.primary_keys p
 ON p.table_schema=t.table_schema AND p.table_name=t.table_name
 WHERE NOT t.is_temp_table AND p.is_enabled AND t.table_schema=` + literal(o.Schema) + " AND t.table_name=" + literal(o.Name)
}

func verticaWriteGuard(keySQL, table, key string) (string, error) {
	for _, id := range []string{table, key} {
		if _, err := strconv.ParseUint(id, 10, 63); err != nil {
			return "", err
		}
	}
	return "EXISTS (" + keySQL + " AND t.table_id=" + table + " AND p.constraint_id=" + key + ")", nil
}

func verticaCompare(column, value string) string {
	// A VARCHAR to VARBINARY cast parses backslash sequences. Escape them
	// before taking bytes to preserve the original value in the predicate.
	bytes := func(expr string) string { return "REPLACE(" + expr + ",CHR(92),CHR(92)||CHR(92))::VARBINARY(8192)" }
	return bytes(column) + "=" + bytes(value)
}
