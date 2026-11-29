package firebird

import (
	"context"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
)

// These are full catalog clauses for read-only presentation. A clause or stored
// expression is not a complete executable CREATE statement.
func appendCatalogDefinition(t *contract.TableStructure, name, kind string, source *string) {
	if source != nil {
		t.Definitions = append(t.Definitions, contract.Definition{Name: name, Kind: kind, SQL: *source})
	}
}

func (s *Session) structureChecks(ctx context.Context, original *ManagedSession, t *contract.TableStructure) error {
	rows, err := s.catalogRows(ctx, original, checkCatalogSQL+sqltext.Literal(t.Name)+" ORDER BY RC.RDB$CONSTRAINT_NAME,T.RDB$TRIGGER_TYPE")
	if err != nil {
		return err
	}
	// A Firebird CHECK owns separate INSERT and UPDATE triggers. Both must
	// describe the same complete condition before publishing one constraint.
	type checkSource struct {
		source         string
		insert, update bool
	}
	checks := map[string]checkSource{}
	var order []string
	for _, row := range rows {
		name := row.text("NAME")
		source := row.optional("SOURCE")
		if !sqltext.ValidName(name) || source == nil || strings.TrimSpace(*source) == "" || row.text("RELATION_NAME") != t.Name || row.text("INACTIVE") != "0" {
			return contract.ErrUnsupported
		}
		check, exists := checks[name]
		if !exists {
			order = append(order, name)
			check.source = *source
		} else if check.source != *source {
			return contract.ErrUnsupported
		}
		switch row.text("TRIGGER_TYPE") {
		case "1":
			if check.insert {
				return contract.ErrUnsupported
			}
			check.insert = true
		case "3":
			if check.update {
				return contract.ErrUnsupported
			}
			check.update = true
		default:
			return contract.ErrUnsupported
		}
		checks[name] = check
	}
	for _, name := range order {
		check := checks[name]
		if !check.insert || !check.update {
			return contract.ErrUnsupported
		}
		appendCatalogDefinition(t, name, "CHECK", &check.source)
	}
	return nil
}

const checkCatalogSQL = `SELECT TRIM(TRAILING FROM RC.RDB$CONSTRAINT_NAME) AS "NAME",
TRIM(TRAILING FROM T.RDB$RELATION_NAME) AS "RELATION_NAME",T.RDB$TRIGGER_TYPE AS "TRIGGER_TYPE",
T.RDB$TRIGGER_INACTIVE AS "INACTIVE",T.RDB$TRIGGER_SOURCE AS "SOURCE"
FROM RDB$RELATION_CONSTRAINTS RC
LEFT JOIN RDB$CHECK_CONSTRAINTS CC ON CC.RDB$CONSTRAINT_NAME=RC.RDB$CONSTRAINT_NAME
LEFT JOIN RDB$TRIGGERS T ON T.RDB$TRIGGER_NAME=CC.RDB$TRIGGER_NAME
WHERE RC.RDB$CONSTRAINT_TYPE='CHECK' AND RC.RDB$RELATION_NAME=`
