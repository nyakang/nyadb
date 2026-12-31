package schemaagent

import (
	"context"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

// JDBC getColumns takes patterns. Check the exact relation before attaching
// the driver metadata, especially when a name contains underscores.
func (s *Session) oscarColumns(ctx context.Context, t *contract.TableStructure) error {
	o := t.Object
	rows, err := s.dataQuery(ctx, `SELECT COLUMN_NAME,DATA_TYPE,DATA_DEFAULT,CHAR_USED FROM ALL_TAB_COLUMNS WHERE OWNER=`+literal(o.Schema)+" AND TABLE_NAME="+literal(o.Name)+" ORDER BY COLUMN_ID", len(t.Columns))
	if err != nil {
		return err
	}
	if len(rows.Columns) != 4 || len(rows.Rows) != len(t.Columns) {
		return agentbridge.ErrProtocol
	}
	for i, r := range rows.Rows {
		c := &t.Columns[i]
		if r[0].Text != c.Name || r[0].Truncated || (r[2].Kind == contract.Null) != (c.Default == nil) {
			return agentbridge.ErrProtocol
		}
		if c.Default != nil && strings.HasPrefix(strings.ToUpper(strings.TrimSpace(*c.Default)), "NEXTVAL(") {
			c.Generated = true
			c.Extra = "serial"
		}
		// Preserve the JDBC display name. Use the catalog type for value
		// validation, including the width of the integer used as a key.
		switch r[1].Text {
		case "INT4":
			c.DataType = "INTEGER"
		case "INT2":
			c.DataType = "SMALLINT"
		case "INT8":
			c.DataType = "BIGINT"
		case "NUMERIC":
			c.DataType = "NUMERIC"
		case "VARCHAR":
			if r[3].Text == "B" {
				c.DataType = "VARCHAR"
			}
		}
	}
	return nil
}

// Only one enabled, validated primary key column on a persistent user
// table is eligible. Include the object ID in each original row snapshot.
func oscarKeySQL(o contract.ObjectRef) string {
	return `SELECT CAST(a.OBJECT_ID AS BIGINT),k.COLUMN_NAME FROM ALL_OBJECTS a
 JOIN ALL_CONSTRAINTS p ON p.OWNER=a.OWNER AND p.TABLE_NAME=a.OBJECT_NAME
 JOIN ALL_CONS_COLUMNS k ON k.OWNER=p.OWNER AND k.CONSTRAINT_NAME=p.CONSTRAINT_NAME AND k.TABLE_NAME=p.TABLE_NAME
 WHERE a.OBJECT_TYPE='TABLE' AND a.TEMPORARY='N' AND a.GENERATED='N' AND a.STATUS='VALID'
 AND p.CONSTRAINT_TYPE='P' AND p.STATUS='ENABLED' AND p.VALIDATED='VALIDATED'
 AND a.OWNER=` + literal(o.Schema) + " AND a.OBJECT_NAME=" + literal(o.Name)
}

// OSCAR treats the schema and table arguments to JDBC column, key and
// index lookups as LIKE patterns, including the supposedly exact key calls.
var oscarPattern = strings.NewReplacer(`\`, `\\`, "_", `\_`, "%", `\%`)
