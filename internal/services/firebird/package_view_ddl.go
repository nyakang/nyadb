package firebird

import (
	"context"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
)

func packageDeclaration(object contract.DBObject) (string, error) {
	source := object.ProgramSource
	if source == nil || source.Header == nil || strings.TrimSpace(*source.Header) == "" {
		return "", contract.ErrUnsupported
	}
	name, err := sqltext.Identifier(object.Name, false)
	if err != nil {
		return "", err
	}
	ddl := "CREATE PACKAGE " + name
	if object.SQLSecurity != "" {
		ddl += "\nSQL SECURITY " + object.SQLSecurity
	}
	ddl += "\nAS\n" + *source.Header
	if source.Body != nil {
		if strings.TrimSpace(*source.Body) == "" {
			return "", contract.ErrUnsupported
		}
		// A package body is a separate statement. A newline before the delimiter
		// preserves a possible trailing line comment in the stored header bytes.
		ddl += "\n;\n\nCREATE PACKAGE BODY " + name + "\nAS\n" + *source.Body
	}
	return ddl, nil
}

const viewColumnsSQL = `SELECT TRIM(TRAILING FROM RDB$FIELD_NAME) AS "NAME",RDB$FIELD_POSITION AS "POSITION" FROM RDB$RELATION_FIELDS WHERE RDB$RELATION_NAME=`

func (s *Session) viewDeclaration(ctx context.Context, original *ManagedSession, name string, source *string, security *string) (string, error) {
	// Firebird5 does not accept a SQL SECURITY clause on a view. Refuse any
	// unexpected explicit catalog setting instead of silently dropping it.
	if source == nil || strings.TrimSpace(*source) == "" || security != nil {
		return "", contract.ErrUnsupported
	}
	quoted, err := sqltext.Identifier(name, false)
	if err != nil {
		return "", err
	}
	fields, err := s.catalogRows(ctx, original, viewColumnsSQL+sqltext.Literal(name)+" ORDER BY RDB$FIELD_POSITION")
	if err != nil {
		return "", err
	}
	if len(fields) == 0 || len(fields) > 4096 {
		return "", contract.ErrUnsupported
	}
	columns := make([]string, 0, len(fields))
	seen := map[string]bool{}
	for i, field := range fields {
		position, err := field.number("POSITION")
		if err != nil || position != int64(i) || seen[field.text("NAME")] {
			return "", contract.ErrUnsupported
		}
		column, err := sqltext.Identifier(field.text("NAME"), false)
		if err != nil {
			return "", err
		}
		seen[field.text("NAME")] = true
		columns = append(columns, column)
	}
	// Explicit output names may differ from query aliases. WITH CHECK OPTION
	// belongs to the complete stored query and is never stripped or inferred.
	return "CREATE VIEW " + quoted + " (\n  " + strings.Join(columns, ",\n  ") + "\n)\nAS\n" + *source, nil
}
