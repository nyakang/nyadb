package firebird

import (
	"context"
	"fmt"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
)

const tableDeclarationFieldsSQL = `SELECT TRIM(TRAILING FROM P.RDB$FIELD_NAME) AS "NAME",P.RDB$FIELD_POSITION AS "POSITION",P.RDB$IDENTITY_TYPE AS "IDENTITY",G.RDB$INITIAL_VALUE AS "IDENTITY_START",G.RDB$GENERATOR_INCREMENT AS "IDENTITY_INCREMENT",F.RDB$COMPUTED_SOURCE AS "COMPUTED",` + parameterFieldsSQL + `FROM RDB$RELATION_FIELDS P` + parameterJoinsSQL + `LEFT JOIN RDB$GENERATORS G ON G.RDB$GENERATOR_NAME=P.RDB$GENERATOR_NAME WHERE P.RDB$RELATION_NAME=`
const tableConstraintsSQL = `SELECT TRIM(TRAILING FROM RC.RDB$CONSTRAINT_NAME) AS "NAME",TRIM(TRAILING FROM RC.RDB$CONSTRAINT_TYPE) AS "KIND",TRIM(TRAILING FROM RC.RDB$INDEX_NAME) AS "INDEX_NAME",I.RDB$INDEX_TYPE AS "DESCENDING",TRIM(TRAILING FROM NN.RDB$TRIGGER_NAME) AS "NOT_NULL_COLUMN",TRIM(TRAILING FROM RC.RDB$DEFERRABLE) AS "DEFERRABLE",TRIM(TRAILING FROM RC.RDB$INITIALLY_DEFERRED) AS "DEFERRED" FROM RDB$RELATION_CONSTRAINTS RC LEFT JOIN RDB$INDICES I ON I.RDB$INDEX_NAME=RC.RDB$INDEX_NAME LEFT JOIN RDB$CHECK_CONSTRAINTS NN ON NN.RDB$CONSTRAINT_NAME=RC.RDB$CONSTRAINT_NAME AND RC.RDB$CONSTRAINT_TYPE='NOT NULL' WHERE RC.RDB$RELATION_NAME=`
const arrayBoundsSQL = `SELECT RDB$DIMENSION AS "POSITION",RDB$LOWER_BOUND AS "LOWER",RDB$UPPER_BOUND AS "UPPER" FROM RDB$FIELD_DIMENSIONS WHERE RDB$FIELD_NAME=`

func (s *Session) tableDeclaration(ctx context.Context, original *ManagedSession, t *contract.TableStructure, relation catalogRow) (string, error) {
	kind := relation.text("RELATION_TYPE")
	if kind != "0" && kind != "4" && kind != "5" {
		return "", contract.ErrUnsupported
	}
	if relation.optional("EXTERNAL_FILE") != nil {
		return "", contract.ErrUnsupported
	}
	security, err := nativeSQLSecurity(relation)
	if err != nil {
		return "", err
	}
	constraints, err := s.catalogRows(ctx, original, tableConstraintsSQL+sqltext.Literal(t.Name)+" ORDER BY RC.RDB$CONSTRAINT_NAME")
	if err != nil {
		return "", err
	}
	notNull := map[string]string{}
	for _, row := range constraints {
		if row.text("DEFERRABLE") != "NO" || row.text("DEFERRED") != "NO" {
			return "", contract.ErrUnsupported
		}
		if row.text("KIND") != "NOT NULL" {
			continue
		}
		name, column := row.text("NAME"), row.text("NOT_NULL_COLUMN")
		if !sqltext.ValidName(name) || !sqltext.ValidName(column) || notNull[column] != "" {
			return "", contract.ErrUnsupported
		}
		notNull[column] = name
	}
	rows, err := s.catalogRows(ctx, original, tableDeclarationFieldsSQL+sqltext.Literal(t.Name)+" ORDER BY P.RDB$FIELD_POSITION")
	if err != nil {
		return "", err
	}
	if len(rows) != len(t.Columns) || len(rows) == 0 {
		return "", contract.ErrUnsupported
	}
	declarations := make([]string, 0, len(rows)+len(constraints))
	for i, row := range rows {
		position, err := row.number("POSITION")
		if err != nil || position+1 != t.Columns[i].Position || row.text("NAME") != t.Columns[i].Name {
			return "", contract.ErrUnsupported
		}
		declaration, err := s.tableColumnDeclaration(ctx, original, row, notNull[row.text("NAME")])
		if err != nil {
			return "", err
		}
		delete(notNull, row.text("NAME"))
		declarations = append(declarations, declaration)
	}
	if len(notNull) != 0 {
		return "", contract.ErrUnsupported
	}
	for _, row := range constraints {
		kind := row.text("KIND")
		if kind == "NOT NULL" {
			continue
		}
		name, err := sqltext.Identifier(row.text("NAME"), false)
		if err != nil {
			return "", err
		}
		declaration := "CONSTRAINT " + name + " "
		switch kind {
		case "PRIMARY KEY", "UNIQUE":
			found := false
			for _, index := range t.Indexes {
				if index.Name != row.text("INDEX_NAME") {
					continue
				}
				if found || !index.Unique || len(index.Columns) == 0 || strings.Contains(index.Type, "EXPRESSION") || strings.Contains(index.Type, "PARTIAL") || strings.Contains(index.Type, "INACTIVE") {
					return "", contract.ErrUnsupported
				}
				columns := make([]string, len(index.Columns))
				for i, column := range index.Columns {
					columns[i], err = sqltext.Identifier(column.Name, false)
					if err != nil {
						return "", err
					}
				}
				declaration += kind + " (" + strings.Join(columns, ", ") + ")"
				found = true
			}
			if !found {
				return "", contract.ErrUnsupported
			}
		case "FOREIGN KEY":
			found := false
			for _, key := range t.ForeignKeys {
				if key.Name != row.text("NAME") {
					continue
				}
				if found || key.ReferencedDatabase != t.Database || len(key.Columns) == 0 {
					return "", contract.ErrUnsupported
				}
				table, err := sqltext.Identifier(key.ReferencedTable, false)
				if err != nil {
					return "", err
				}
				columns, targets := make([]string, len(key.Columns)), make([]string, len(key.Columns))
				for i, column := range key.Columns {
					columns[i], err = sqltext.Identifier(column.Name, false)
					if err != nil {
						return "", err
					}
					targets[i], err = sqltext.Identifier(column.ReferencedName, false)
					if err != nil {
						return "", err
					}
				}
				declaration += "FOREIGN KEY (" + strings.Join(columns, ", ") + ") REFERENCES " + table + " (" + strings.Join(targets, ", ") + ")"
				for _, rule := range []struct{ label, value string }{{"UPDATE", key.OnUpdate}, {"DELETE", key.OnDelete}} {
					switch rule.value {
					case "NO ACTION", "RESTRICT", "CASCADE", "SET NULL", "SET DEFAULT":
					default:
						return "", contract.ErrUnsupported
					}
					declaration += " ON " + rule.label + " " + rule.value
				}
				found = true
			}
			if !found {
				return "", contract.ErrUnsupported
			}
		case "CHECK":
			found := false
			for _, source := range t.Definitions {
				if source.Name == row.text("NAME") && source.Kind == "CHECK" {
					if found || strings.TrimSpace(source.SQL) == "" {
						return "", contract.ErrUnsupported
					}
					declaration += source.SQL
					found = true
				}
			}
			if !found {
				return "", contract.ErrUnsupported
			}
		default:
			return "", contract.ErrUnsupported
		}
		if kind != "CHECK" {
			index, err := sqltext.Identifier(row.text("INDEX_NAME"), false)
			if err != nil {
				return "", err
			}
			direction := "ASCENDING"
			switch row.text("DESCENDING") {
			case "1":
				direction = "DESCENDING"
			case "", "0":
			default:
				return "", contract.ErrUnsupported
			}
			declaration += " USING " + direction + " INDEX " + index
		}
		declarations = append(declarations, declaration)
	}
	name, err := sqltext.Identifier(t.Name, false)
	if err != nil {
		return "", err
	}
	ddl := "CREATE TABLE "
	if kind == "4" || kind == "5" {
		ddl = "CREATE GLOBAL TEMPORARY TABLE "
	}
	ddl += name + " (\n  " + strings.Join(declarations, ",\n  ") + "\n)"
	if kind == "4" {
		ddl += "\nON COMMIT PRESERVE ROWS"
	} else if kind == "5" {
		ddl += "\nON COMMIT DELETE ROWS"
	}
	if security != "" {
		ddl += "\nSQL SECURITY " + security
	}
	return ddl, nil
}

func (s *Session) tableColumnDeclaration(ctx context.Context, original *ManagedSession, row catalogRow, notNullName string) (string, error) {
	name, err := sqltext.Identifier(row.text("NAME"), false)
	if err != nil {
		return "", err
	}
	domain := row.text("DOMAIN")
	if !sqltext.ValidName(domain) {
		return "", contract.ErrUnsupported
	}
	declaredDomain := !strings.HasPrefix(domain, "RDB$")
	typ := ""
	if declaredDomain {
		typ, err = sqltext.Identifier(domain, false)
		if err != nil {
			return "", err
		}
	} else {
		typ, err = s.catalogFieldType(ctx, original, domain, row)
		if err != nil {
			return "", err
		}
	}
	declaration := name + " " + typ
	computed, identity, defaultSource := row.optional("COMPUTED"), row.optional("IDENTITY"), row.optional("DEFAULT_SOURCE")
	if computed != nil {
		if strings.TrimSpace(*computed) == "" || identity != nil || defaultSource != nil || declaredDomain {
			return "", contract.ErrUnsupported
		}
		declaration += " COMPUTED BY " + *computed
	} else if identity != nil {
		if defaultSource != nil || declaredDomain {
			return "", contract.ErrUnsupported
		}
		mode := "ALWAYS"
		if *identity == "1" {
			mode = "BY DEFAULT"
		} else if *identity != "0" {
			return "", contract.ErrUnsupported
		}
		start, e1 := row.number("IDENTITY_START")
		increment, e2 := row.number("IDENTITY_INCREMENT")
		if e1 != nil || e2 != nil || increment == 0 {
			return "", contract.ErrUnsupported
		}
		declaration += fmt.Sprintf(" GENERATED %s AS IDENTITY (START WITH %d INCREMENT BY %d)", mode, start, increment)
	} else if defaultSource != nil {
		if strings.TrimSpace(*defaultSource) == "" {
			return "", contract.ErrUnsupported
		}
		declaration += " " + *defaultSource
	}
	if notNullName != "" {
		if row.text("NOT_NULL") != "1" {
			return "", contract.ErrUnsupported
		}
		name, err := sqltext.Identifier(notNullName, false)
		if err != nil {
			return "", err
		}
		declaration += " CONSTRAINT " + name + " NOT NULL"
	} else if row.text("NOT_NULL") == "1" && identity == nil {
		return "", contract.ErrUnsupported
	}
	if !declaredDomain || row.optional("OVERRIDE_COLLATION") != nil {
		if collation := row.optional("COLLATION"); collation != nil {
			quoted, err := sqltext.Identifier(*collation, false)
			if err != nil {
				return "", err
			}
			declaration += " COLLATE " + quoted
		} else if row.optional("OVERRIDE_COLLATION") != nil {
			return "", contract.ErrUnsupported
		}
	}
	return declaration, nil
}

// catalogFieldType retains direct field type and native ordered array bounds.
func (s *Session) catalogFieldType(ctx context.Context, original *ManagedSession, domain string, row catalogRow) (string, error) {
	scalar := catalogRow{}
	for k, v := range row {
		scalar[k] = v
	}
	delete(scalar, "DIMENSIONS")
	typ, err := parameterType(scalar)
	if err != nil {
		return "", err
	}
	if dimensions := row.optional("DIMENSIONS"); dimensions != nil {
		count, err := row.number("DIMENSIONS")
		if err != nil || count < 1 || count > 16 {
			return "", contract.ErrUnsupported
		}
		bounds, err := s.catalogRows(ctx, original, arrayBoundsSQL+sqltext.Literal(domain)+" ORDER BY RDB$DIMENSION")
		if err != nil {
			return "", err
		}
		if int64(len(bounds)) != count {
			return "", contract.ErrUnsupported
		}
		parts := make([]string, len(bounds))
		for i, bound := range bounds {
			position, e1 := bound.number("POSITION")
			lower, e2 := bound.number("LOWER")
			upper, e3 := bound.number("UPPER")
			if e1 != nil || e2 != nil || e3 != nil || position != int64(i) || lower > upper {
				return "", contract.ErrUnsupported
			}
			parts[i] = fmt.Sprintf("%d:%d", lower, upper)
		}
		suffix := "[" + strings.Join(parts, ", ") + "]"
		if at := strings.Index(typ, " CHARACTER SET "); at >= 0 {
			typ = typ[:at] + suffix + typ[at:]
		} else {
			typ += suffix
		}
	}
	return typ, nil
}
