package firebird

import (
	"fmt"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
)

// Firebird stores DML events as ordered two-bit event numbers, DDL events as
// a 64-bit mask, and database events as a separate fixed enumeration.
func triggerEvents(code int64, relation bool) (string, error) {
	if relation {
		if code < 1 || code > 114 {
			return "", contract.ErrUnsupported
		}
		timing := "AFTER "
		if code%2 == 1 {
			timing = "BEFORE "
		}
		encoded := (code + 1) / 2
		events := []string{}
		seen := uint8(0)
		for encoded != 0 {
			event := encoded & 3
			if event == 0 || seen&(1<<event) != 0 || len(events) == 3 {
				return "", contract.ErrUnsupported
			}
			seen |= 1 << event
			events = append(events, []string{"", "INSERT", "UPDATE", "DELETE"}[event])
			encoded >>= 2
		}
		return timing + strings.Join(events, " OR "), nil
	}
	if code >= 8192 && code <= 8196 {
		return "ON " + []string{"CONNECT", "DISCONNECT", "TRANSACTION START", "TRANSACTION COMMIT", "TRANSACTION ROLLBACK"}[code-8192], nil
	}
	if code < 0 || code&16384 == 0 {
		return "", contract.ErrUnsupported
	}
	timing := "BEFORE "
	if code&1 != 0 {
		timing = "AFTER "
	}
	// Native ANY DDL has every future event bit set except the database flag.
	if code&^1 == 0x7fffffffffffdffe {
		return timing + "ANY DDL STATEMENT", nil
	}
	events := []string{}
	remaining := uint64(code) &^ uint64(16385)
	for bit, event := range firebirdDDLEvents {
		if remaining&(uint64(1)<<bit) == 0 {
			continue
		}
		if event == "" {
			return "", contract.ErrUnsupported
		}
		events = append(events, event)
		remaining &^= uint64(1) << bit
	}
	if remaining != 0 || len(events) == 0 {
		return "", contract.ErrUnsupported
	}
	return timing + strings.Join(events, " OR "), nil
}

// Bit positions were independently created and read on the native server.
var firebirdDDLEvents = [...]string{
	1: "CREATE TABLE", 2: "ALTER TABLE", 3: "DROP TABLE",
	4: "CREATE PROCEDURE", 5: "ALTER PROCEDURE", 6: "DROP PROCEDURE",
	7: "CREATE FUNCTION", 8: "ALTER FUNCTION", 9: "DROP FUNCTION",
	10: "CREATE TRIGGER", 11: "ALTER TRIGGER", 12: "DROP TRIGGER",
	16: "CREATE EXCEPTION", 17: "ALTER EXCEPTION", 18: "DROP EXCEPTION",
	19: "CREATE VIEW", 20: "ALTER VIEW", 21: "DROP VIEW",
	22: "CREATE DOMAIN", 23: "ALTER DOMAIN", 24: "DROP DOMAIN",
	25: "CREATE ROLE", 26: "ALTER ROLE", 27: "DROP ROLE",
	28: "CREATE INDEX", 29: "ALTER INDEX", 30: "DROP INDEX",
	31: "CREATE SEQUENCE", 32: "ALTER SEQUENCE", 33: "DROP SEQUENCE",
	34: "CREATE USER", 35: "ALTER USER", 36: "DROP USER",
	37: "CREATE COLLATION", 38: "DROP COLLATION", 39: "ALTER CHARACTER SET",
	40: "CREATE PACKAGE", 41: "ALTER PACKAGE", 42: "DROP PACKAGE",
	43: "CREATE PACKAGE BODY", 44: "DROP PACKAGE BODY",
	45: "CREATE MAPPING", 46: "ALTER MAPPING", 47: "DROP MAPPING",
}

func triggerDeclaration(object contract.DBObject, row catalogRow) (string, error) {
	source := row.optional("SOURCE")
	if source == nil || strings.TrimSpace(*source) == "" || row.text("ENGINE") != "" || row.text("ENTRYPOINT") != "" {
		return "", contract.ErrUnsupported
	}
	name, err := sqltext.Identifier(object.Name, false)
	if err != nil {
		return "", err
	}
	code, e1 := row.number("TRIGGER_TYPE")
	position, e2 := row.number("POSITION")
	if e1 != nil || e2 != nil || position < 0 || position > 32767 {
		return "", contract.ErrUnsupported
	}
	relation := row.optional("RELATION_NAME")
	events, err := triggerEvents(code, relation != nil)
	if err != nil {
		return "", err
	}
	ddl := "CREATE TRIGGER " + name
	if relation != nil {
		quoted, err := sqltext.Identifier(*relation, false)
		if err != nil {
			return "", err
		}
		ddl += " FOR " + quoted
	}
	if object.Status != "ACTIVE" && object.Status != "INACTIVE" {
		return "", contract.ErrUnsupported
	}
	ddl += "\n" + object.Status + " " + events + fmt.Sprintf(" POSITION %d", position)
	if object.SQLSecurity != "" {
		ddl += "\nSQL SECURITY " + object.SQLSecurity
	}
	// Native PSQL trigger text contains AS (and may contain original comments
	// before it). Append those bytes directly; never insert a fabricated body.
	return ddl + "\n" + *source, nil
}
