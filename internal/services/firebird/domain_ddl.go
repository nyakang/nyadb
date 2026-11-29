package firebird

import (
	"context"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
)

const domainDeclarationSQL = `SELECT TRIM(TRAILING FROM F.RDB$FIELD_NAME) AS "NAME",F.RDB$FIELD_TYPE AS "TYPE_CODE",F.RDB$FIELD_SUB_TYPE AS "SUBTYPE",F.RDB$FIELD_PRECISION AS "PRECISION",F.RDB$FIELD_SCALE AS "SCALE",F.RDB$CHARACTER_LENGTH AS "CHAR_LENGTH",F.RDB$DIMENSIONS AS "DIMENSIONS",F.RDB$SEGMENT_LENGTH AS "SEGMENT_LENGTH",F.RDB$NULL_FLAG AS "NOT_NULL",F.RDB$DEFAULT_SOURCE AS "DEFAULT_SOURCE",F.RDB$VALIDATION_SOURCE AS "CHECK_SOURCE",F.RDB$COMPUTED_SOURCE AS "COMPUTED",F.RDB$DESCRIPTION AS "DESCRIPTION",TRIM(TRAILING FROM CS.RDB$CHARACTER_SET_NAME) AS "CHARSET",TRIM(TRAILING FROM C.RDB$COLLATION_NAME) AS "COLLATION" FROM RDB$FIELDS F LEFT JOIN RDB$CHARACTER_SETS CS ON CS.RDB$CHARACTER_SET_ID=F.RDB$CHARACTER_SET_ID LEFT JOIN RDB$COLLATIONS C ON C.RDB$CHARACTER_SET_ID=F.RDB$CHARACTER_SET_ID AND C.RDB$COLLATION_ID=F.RDB$COLLATION_ID WHERE COALESCE(F.RDB$SYSTEM_FLAG,0)=0 AND F.RDB$FIELD_NAME=`

// A named domain is a prerequisite of its table, not an inline field override.
// Its original default/check/comment source comes from the same read snapshot.
func (s *Session) domainDefinitions(ctx context.Context, original *ManagedSession, name string) ([]contract.Definition, error) {
	quoted, err := sqltext.Identifier(name, false)
	if err != nil || strings.HasPrefix(name, "RDB$") {
		return nil, contract.ErrUnsupported
	}
	rows, err := s.catalogRows(ctx, original, domainDeclarationSQL+sqltext.Literal(name))
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 || rows[0].text("NAME") != name || rows[0].optional("COMPUTED") != nil {
		return nil, contract.ErrUnsupported
	}
	row := rows[0]
	typ, err := s.catalogFieldType(ctx, original, name, row)
	if err != nil {
		return nil, err
	}
	ddl := "CREATE DOMAIN " + quoted + " AS " + typ
	if value := row.optional("DEFAULT_SOURCE"); value != nil {
		if strings.TrimSpace(*value) == "" {
			return nil, contract.ErrUnsupported
		}
		ddl += "\n" + *value
	}
	switch row.text("NOT_NULL") {
	case "1":
		ddl += "\nNOT NULL"
	case "", "0":
	default:
		return nil, contract.ErrUnsupported
	}
	if value := row.optional("CHECK_SOURCE"); value != nil {
		if strings.TrimSpace(*value) == "" {
			return nil, contract.ErrUnsupported
		}
		ddl += "\n" + *value
	}
	if value := row.optional("COLLATION"); value != nil {
		collation, e := sqltext.Identifier(*value, false)
		if e != nil {
			return nil, e
		}
		ddl += "\nCOLLATE " + collation
	}
	out := []contract.Definition{{Name: name, Kind: "DOMAIN DDL", SQL: ddl}}
	if comment := row.optional("DESCRIPTION"); comment != nil {
		out = append(out, contract.Definition{Name: name, Kind: "DOMAIN COMMENT DDL", SQL: "COMMENT ON DOMAIN " + quoted + " IS " + sqltext.Literal(*comment)})
	}
	return out, nil
}
