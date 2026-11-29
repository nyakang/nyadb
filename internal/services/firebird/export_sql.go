package firebird

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
)

var errExportSQLLimit = fmt.Errorf("%w: Firebird SQL export statement exceeds the 8 MiB execution limit", contract.ErrDataExportIncomplete)

// SQL contains single-row INSERTs for the originally selected table. A Firebird
// database is an attachment target, never an SQL schema qualifier. No connection,
// transaction, generator-restart or replay commands are added to the file.
func exportInsert(object contract.ObjectRef, columns []contract.StructureColumn, values []contract.DataValue) (string, error) {
	if object.Kind != "table" || !sqltext.ValidName(object.Name) || len(columns) == 0 || len(columns) != len(values) {
		return "", contract.ErrUnsupported
	}
	var names, literals []string
	override := false
	total := 0
	for i, c := range columns {
		v := values[i]
		total += len(v.Text) + len(v.Bytes)
		if total > contract.DataExportRowMaxBytes || len(v.Text)+len(v.Bytes) > contract.DataExportFieldMaxBytes {
			return "", contract.ErrDataEditLimit
		}
		if v.Default {
			return "", contract.ErrDataPage
		}
		if c.Generated {
			switch c.Generation {
			case contract.GenerationComputed:
				continue
			case contract.GenerationIdentityAlways:
				override = true
			case contract.GenerationIdentityDefault:
			default:
				return "", contract.ErrUnsupported
			}
		} else if c.Generation != "" {
			return "", contract.ErrUnsupported
		}
		literal, err := editLiteral(c, v)
		if c.DataType == "DECFLOAT" && !v.Null {
			if v.Kind != contract.Decimal || !editNumber.MatchString(v.Text) || len(v.Text) > 128 || c.NumericPrecision == nil || (*c.NumericPrecision != 16 && *c.NumericPrecision != 34) {
				return "", contract.ErrUnsupported
			}
			// Values came from this original native read; never accept rounded editor
			// input through this path. CAST restores the native DECFLOAT width.
			literal = "CAST(" + sqltext.Literal(v.Text) + " AS DECFLOAT(" + strconv.FormatInt(*c.NumericPrecision, 10) + "))"
			err = nil
		}
		if err != nil {
			return "", err
		}
		names = append(names, quotedName(c.Name))
		literals = append(literals, literal)
	}
	if len(names) == 0 {
		return "", contract.ErrUnsupported
	}
	clause := ""
	if override {
		clause = " OVERRIDING SYSTEM VALUE"
	}
	statement := "INSERT INTO " + quotedName(object.Name) + "(" + strings.Join(names, ",") + ")" + clause + " VALUES(" + strings.Join(literals, ",") + ");\n"
	if len(statement) > sqltext.FirebirdMaxSourceBytes {
		return "", errExportSQLLimit
	}
	return statement, nil
}
