package firebird

import (
	"context"
	"fmt"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
)

// Parameter catalogs are read through the same immutable metadata transaction as
// their owning routine. Unique aliases avoid confusing parameter and domain flags.
const parameterFieldsSQL = `TRIM(TRAILING FROM P.RDB$FIELD_SOURCE) AS "DOMAIN",P.RDB$DEFAULT_SOURCE AS "DEFAULT_SOURCE",P.RDB$NULL_FLAG AS "NOT_NULL",P.RDB$COLLATION_ID AS "OVERRIDE_COLLATION",TRIM(TRAILING FROM P.RDB$RELATION_NAME) AS "RELATION",TRIM(TRAILING FROM P.RDB$FIELD_NAME) AS "COLUMN",F.RDB$FIELD_TYPE AS "TYPE_CODE",F.RDB$FIELD_SUB_TYPE AS "SUBTYPE",F.RDB$FIELD_PRECISION AS "PRECISION",F.RDB$FIELD_SCALE AS "SCALE",F.RDB$CHARACTER_LENGTH AS "CHAR_LENGTH",F.RDB$DIMENSIONS AS "DIMENSIONS",F.RDB$SEGMENT_LENGTH AS "SEGMENT_LENGTH",TRIM(TRAILING FROM CS.RDB$CHARACTER_SET_NAME) AS "CHARSET",TRIM(TRAILING FROM C.RDB$COLLATION_NAME) AS "COLLATION" `
const parameterJoinsSQL = ` LEFT JOIN RDB$FIELDS F ON F.RDB$FIELD_NAME=P.RDB$FIELD_SOURCE LEFT JOIN RDB$CHARACTER_SETS CS ON CS.RDB$CHARACTER_SET_ID=F.RDB$CHARACTER_SET_ID LEFT JOIN RDB$COLLATIONS C ON C.RDB$CHARACTER_SET_ID=F.RDB$CHARACTER_SET_ID AND C.RDB$COLLATION_ID=COALESCE(P.RDB$COLLATION_ID,F.RDB$COLLATION_ID) `
const procedureParametersSQL = `SELECT TRIM(TRAILING FROM P.RDB$PROCEDURE_NAME) AS "ROUTINE",TRIM(TRAILING FROM P.RDB$PARAMETER_NAME) AS "NAME",P.RDB$PARAMETER_TYPE AS "DIRECTION",P.RDB$PARAMETER_NUMBER AS "POSITION",P.RDB$PARAMETER_MECHANISM AS "MECHANISM",` + parameterFieldsSQL + `FROM RDB$PROCEDURE_PARAMETERS P` + parameterJoinsSQL + `WHERE P.RDB$PACKAGE_NAME IS NULL ORDER BY P.RDB$PROCEDURE_NAME,P.RDB$PARAMETER_TYPE,P.RDB$PARAMETER_NUMBER`
const functionArgumentsSQL = `SELECT TRIM(TRAILING FROM P.RDB$FUNCTION_NAME) AS "ROUTINE",TRIM(TRAILING FROM P.RDB$ARGUMENT_NAME) AS "NAME",P.RDB$ARGUMENT_POSITION AS "POSITION",P.RDB$ARGUMENT_MECHANISM AS "MECHANISM",` + parameterFieldsSQL + `FROM RDB$FUNCTION_ARGUMENTS P` + parameterJoinsSQL + `WHERE P.RDB$PACKAGE_NAME IS NULL ORDER BY P.RDB$FUNCTION_NAME,P.RDB$ARGUMENT_POSITION`

func (s *Session) routineParameters(ctx context.Context, original *ManagedSession, kind string) (map[string][]catalogRow, error) {
	query := procedureParametersSQL
	if kind == "function" {
		query = functionArgumentsSQL
	}
	rows, err := s.catalogRows(ctx, original, query)
	if err != nil {
		return nil, err
	}
	out := map[string][]catalogRow{}
	for _, row := range rows {
		out[row.text("ROUTINE")] = append(out[row.text("ROUTINE")], row)
	}
	return out, nil
}

// routineDeclaration deliberately excludes legacy UDF, UDR and package members.
// Their declaration grammars and ownership are different from standalone PSQL.
func routineDeclaration(kind, name, security string, metadata catalogRow, rows []catalogRow) (string, error) {
	body := metadata.optional("SOURCE")
	if body == nil || metadata.text("PACKAGE") != "" || metadata.text("ENGINE") != "" || metadata.text("MODULE") != "" {
		return "", contract.ErrUnsupported
	}
	var inputs, outputs []string
	returnType := ""
	for i, row := range rows {
		position, err := row.number("POSITION")
		if err != nil {
			return "", err
		}
		if kind == "function" {
			if position != int64(i) {
				return "", contract.ErrUnsupported
			}
			if position == 0 {
				if row.optional("NAME") != nil || row.optional("DEFAULT_SOURCE") != nil {
					return "", contract.ErrUnsupported
				}
				returnType, err = parameterDeclaration(row, false)
				if err != nil {
					return "", err
				}
				continue
			}
		}
		text, err := parameterDeclaration(row, true)
		if err != nil {
			return "", err
		}
		if kind == "function" || row.text("DIRECTION") == "0" {
			if kind == "procedure" && position != int64(len(inputs)) {
				return "", contract.ErrUnsupported
			}
			inputs = append(inputs, text)
		} else if row.text("DIRECTION") == "1" && position == int64(len(outputs)) && row.optional("DEFAULT_SOURCE") == nil {
			outputs = append(outputs, text)
		} else {
			return "", contract.ErrUnsupported
		}
	}
	ddl := "CREATE " + strings.ToUpper(kind) + " " + name
	if len(inputs) > 0 {
		ddl += " (\n  " + strings.Join(inputs, ",\n  ") + "\n)"
	}
	if kind == "function" {
		if returnType == "" || metadata.text("RETURN_ARGUMENT") != "0" {
			return "", contract.ErrUnsupported
		}
		ddl += "\nRETURNS " + returnType
		switch metadata.text("DETERMINISTIC") {
		case "true":
			ddl += "\nDETERMINISTIC"
		case "false", "":
		default:
			return "", contract.ErrUnsupported
		}
	} else {
		inCount, e1 := metadata.number("INPUTS")
		outCount, e2 := metadata.number("OUTPUTS")
		if e1 != nil || e2 != nil || inCount != int64(len(inputs)) || outCount != int64(len(outputs)) {
			return "", contract.ErrUnsupported
		}
		if len(outputs) > 0 {
			ddl += "\nRETURNS (\n  " + strings.Join(outputs, ",\n  ") + "\n)"
		}
	}
	if security != "" {
		ddl += "\nSQL SECURITY " + security
	}
	return ddl + "\nAS\n" + *body, nil
}

func parameterDeclaration(row catalogRow, named bool) (string, error) {
	var declaration string
	if named {
		name, err := sqltext.Identifier(row.text("NAME"), false)
		if err != nil {
			return "", err
		}
		declaration = name + " "
	}
	domain := row.text("DOMAIN")
	if !sqltext.ValidName(domain) {
		return "", contract.ErrUnsupported
	}
	mechanism, err := row.number("MECHANISM")
	if err != nil {
		return "", err
	}
	inherited := false
	switch mechanism {
	case 0:
		if row.optional("RELATION") != nil || row.optional("COLUMN") != nil {
			return "", contract.ErrUnsupported
		}
		// Firebird rejects user-created domains whose names begin RDB$.
		if !strings.HasPrefix(domain, "RDB$") {
			quoted, err := sqltext.Identifier(domain, false)
			if err != nil {
				return "", err
			}
			declaration += quoted
			inherited = true
		} else {
			typ, err := parameterType(row)
			if err != nil {
				return "", err
			}
			declaration += typ
		}
	case 1:
		declaration += "TYPE OF "
		relation, column := row.optional("RELATION"), row.optional("COLUMN")
		if relation != nil && column != nil {
			table, err := sqltext.Identifier(*relation, false)
			if err != nil {
				return "", err
			}
			field, err := sqltext.Identifier(*column, false)
			if err != nil {
				return "", err
			}
			declaration += "COLUMN " + table + "." + field
		} else if relation == nil && column == nil {
			quoted, err := sqltext.Identifier(domain, false)
			if err != nil || strings.HasPrefix(domain, "RDB$") {
				return "", contract.ErrUnsupported
			}
			declaration += quoted
		} else {
			return "", contract.ErrUnsupported
		}
		inherited = true
	default:
		return "", contract.ErrUnsupported
	}
	switch row.text("NOT_NULL") {
	case "1":
		declaration += " NOT NULL"
	case "", "0":
	default:
		return "", contract.ErrUnsupported
	}
	// Do not turn inherited domain/column collation into a parameter override.
	if !inherited || row.optional("OVERRIDE_COLLATION") != nil {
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
	if value := row.optional("DEFAULT_SOURCE"); value != nil {
		if !named || strings.TrimSpace(*value) == "" {
			return "", contract.ErrUnsupported
		}
		declaration += " " + *value
	}
	return declaration, nil
}

func parameterType(row catalogRow) (string, error) {
	if dimensions := row.optional("DIMENSIONS"); dimensions != nil && *dimensions != "0" {
		return "", contract.ErrUnsupported
	}
	code, err := row.number("TYPE_CODE")
	if err != nil {
		return "", err
	}
	typ := ""
	switch code {
	case 7, 8, 16, 26:
		switch row.text("SUBTYPE") {
		case "1", "2":
			precision, e1 := row.number("PRECISION")
			scale, e2 := row.number("SCALE")
			if e1 != nil || e2 != nil || precision < 1 || precision > 38 || scale > 0 || -scale > precision {
				return "", contract.ErrUnsupported
			}
			typ = "NUMERIC"
			if row.text("SUBTYPE") == "2" {
				typ = "DECIMAL"
			}
			typ += fmt.Sprintf("(%d,%d)", precision, -scale)
		case "0", "":
			if row.text("SCALE") != "0" {
				return "", contract.ErrUnsupported
			}
			typ = map[int64]string{7: "SMALLINT", 8: "INTEGER", 16: "BIGINT", 26: "INT128"}[code]
		default:
			return "", contract.ErrUnsupported
		}
	case 14, 37:
		length, err := row.number("CHAR_LENGTH")
		if err != nil || length < 1 || length > 32765 {
			return "", contract.ErrUnsupported
		}
		switch row.text("SUBTYPE") {
		case "0", "":
			typ = "CHAR"
			if code == 37 {
				typ = "VARCHAR"
			}
		case "1":
			if row.text("CHARSET") != "OCTETS" {
				return "", contract.ErrUnsupported
			}
			typ = "BINARY"
			if code == 37 {
				typ = "VARBINARY"
			}
		default:
			return "", contract.ErrUnsupported
		}
		typ += fmt.Sprintf("(%d)", length)
	case 261:
		subtype, err := row.number("SUBTYPE")
		if err != nil || subtype < -32768 || subtype > 32767 {
			return "", contract.ErrUnsupported
		}
		typ = fmt.Sprintf("BLOB SUB_TYPE %d", subtype)
		if row.optional("SEGMENT_LENGTH") != nil {
			segment, err := row.number("SEGMENT_LENGTH")
			if err != nil || segment < 0 || segment > 65535 {
				return "", contract.ErrUnsupported
			}
			if segment > 0 {
				typ += fmt.Sprintf(" SEGMENT SIZE %d", segment)
			}
		}
	case 10, 27:
		// Dialect 1 stores some NUMERIC/DECIMAL declarations as scaled
		// floating fields without retaining their precision or subtype.
		// Recreating those as plain FLOAT/DOUBLE loses the native scale and
		// changes JDBC values. The original declaration cannot be inferred.
		if scale, err := row.number("SCALE"); err != nil || scale != 0 {
			return "", contract.ErrUnsupported
		}
		typ = map[int64]string{10: "FLOAT", 27: "DOUBLE PRECISION"}[code]
	default:
		typ = map[int64]string{12: "DATE", 13: "TIME", 35: "TIMESTAMP", 23: "BOOLEAN", 24: "DECFLOAT(16)", 25: "DECFLOAT(34)", 28: "TIME WITH TIME ZONE", 29: "TIMESTAMP WITH TIME ZONE"}[code]
		if typ == "" {
			return "", contract.ErrUnsupported
		}
	}
	if code == 14 || code == 37 || code == 261 && row.text("SUBTYPE") == "1" {
		charset, err := sqltext.Identifier(row.text("CHARSET"), false)
		if err != nil {
			return "", err
		}
		// BINARY/VARBINARY already declare OCTETS and reject CHARACTER SET.
		if row.text("SUBTYPE") != "1" || code == 261 {
			typ += " CHARACTER SET " + charset
		}
	}
	return typ, nil
}
