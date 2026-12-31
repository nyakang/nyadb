package engines

import (
	"context"
	"regexp"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (d hiveSourceDialect) schemas(ctx context.Context, q queryer) ([]string, error) {
	if d.kind != connections.Impala {
		return d.hiveDialect.schemas(ctx, q)
	}
	rows, err := q.QueryContext(ctx, "SHOW DATABASES")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		var comment any
		if err = rows.Scan(&name, &comment); err != nil {
			return nil, err
		}
		if name != "" && name != "_impala_builtins" {
			names = append(names, name)
		}
	}
	return names, rows.Err()
}

// Impala requires an ORDER BY even with OFFSET 0. The first scalar column
// gives a live order, without asserting uniqueness or a stable cursor.
func impalaDefaultSort(t contract.Table) []contract.Sort {
	for _, f := range t.Columns {
		switch canonicalDataType(f.DatabaseType) {
		case "boolean", "tinyint", "smallint", "int", "bigint", "float", "double", "decimal", "string", "char", "varchar", "timestamp", "date":
			return []contract.Sort{{Column: f.Name}}
		}
	}
	return nil
}

var impalaDecimal = regexp.MustCompile(`^decimal\([0-9]{1,2}, *[0-9]{1,2}\)$`)

// Impala disallows comparing strings and numbers. Only known primitive
// names may be inserted into a CAST, never arbitrary server metadata.
func impalaFilterArgument(f contract.Field, v contract.Cell, op string) (string, error) {
	if v.Kind != contract.Text {
		return "?", nil
	}
	typ := strings.TrimSpace(strings.ToLower(f.DatabaseType))
	switch canonicalDataType(typ) {
	case "string", "char", "varchar":
		return "?", nil
	}
	if op == "LIKE" {
		return "", contract.ErrUnsupported
	}
	switch typ {
	case "tinyint", "smallint", "int", "bigint", "float", "double", "timestamp", "date":
	case "boolean":
		if !strings.EqualFold(v.Text, "true") && !strings.EqualFold(v.Text, "false") {
			return "", connections.ErrInvalid
		}
		return "(lower(?) = 'true')", nil
	default:
		if !impalaDecimal.MatchString(typ) {
			return "", contract.ErrUnsupported
		}
	}
	return "CAST(? AS " + typ + ")", nil
}
