package firebird

import (
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
)

// Constraint-backed indexes belong to their table declaration. Independent
// indexes retain their native expression/predicate and explicit inactive state.
func indexDeclaration(table string, rows []catalogRow) (string, error) {
	if len(rows) == 0 || rows[0].optional("CONSTRAINT_TYPE") != nil {
		return "", contract.ErrUnsupported
	}
	row := rows[0]
	name, err := sqltext.Identifier(row.text("NAME"), false)
	if err != nil {
		return "", err
	}
	parent, err := sqltext.Identifier(table, false)
	if err != nil {
		return "", err
	}
	ddl := "CREATE "
	switch row.text("IS_UNIQUE") {
	case "1":
		ddl += "UNIQUE "
	case "", "0":
	default:
		return "", contract.ErrUnsupported
	}
	switch row.text("DESCENDING") {
	case "1":
		ddl += "DESCENDING "
	case "", "0":
		ddl += "ASCENDING "
	default:
		return "", contract.ErrUnsupported
	}
	ddl += "INDEX " + name + " ON " + parent + " "
	segments, err := row.number("SEGMENTS")
	if err != nil {
		return "", err
	}
	if expression := row.optional("EXPRESSION"); expression != nil {
		if len(rows) != 1 || segments != 0 || row.optional("COLUMN_NAME") != nil || strings.TrimSpace(*expression) == "" {
			return "", contract.ErrUnsupported
		}
		ddl += "COMPUTED BY " + *expression
	} else {
		if segments < 1 || segments != int64(len(rows)) {
			return "", contract.ErrUnsupported
		}
		columns := make([]string, len(rows))
		for i, part := range rows {
			position, err := part.number("POSITION")
			if err != nil || position != int64(i) || part.text("NAME") != row.text("NAME") {
				return "", contract.ErrUnsupported
			}
			columns[i], err = sqltext.Identifier(part.text("COLUMN_NAME"), false)
			if err != nil {
				return "", err
			}
		}
		ddl += "(" + strings.Join(columns, ", ") + ")"
	}
	if condition := row.optional("CONDITION"); condition != nil {
		if strings.TrimSpace(*condition) == "" {
			return "", contract.ErrUnsupported
		}
		ddl += "\n" + *condition
	}
	switch row.text("INACTIVE") {
	case "1":
		// The newline also keeps a trailing source comment away from the
		// statement separator. CREATE INACTIVE INDEX is not native grammar.
		ddl += "\n;\nALTER INDEX " + name + " INACTIVE"
	case "", "0":
	default:
		return "", contract.ErrUnsupported
	}
	return ddl, nil
}
