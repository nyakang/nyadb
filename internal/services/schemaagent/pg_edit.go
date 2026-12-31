package schemaagent

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

var pgName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*$`)

func (s *Session) editName(name string) bool {
	if s.mode != "" {
		return pgName.MatchString(name)
	}
	return ordinaryName.MatchString(name)
}

// Vastbase B keeps the original spelling in get_columns but folds
// unquoted identifiers to lowercase in pg_attribute.
func (s *Session) pgColumnMatches(catalog, driver string) bool {
	return catalog == driver || s.desc.Kind == connections.Vastbase && s.mode == "B" && pgName.MatchString(driver) && catalog == strings.ToLower(driver)
}

// Preserve the driver's display name. Derive widths from the actual relation,
// including when the reported JDBC type contains no precision or length.
func pgColumn(c *contract.StructureColumn, oid, mod string) {
	if c.Default != nil && (strings.EqualFold(*c.Default, "AUTO_INCREMENT") || strings.HasPrefix(strings.ToLower(strings.TrimSpace(*c.Default)), "nextval(")) {
		c.Generated = true
		c.Extra = "serial"
	}
	switch oid {
	case "21":
		c.DataType = "SMALLINT"
	case "23":
		c.DataType = "INTEGER"
	case "20":
		c.DataType = "BIGINT"
	case "1043", "1700":
		typmod, err := strconv.ParseInt(mod, 10, 32)
		if err != nil || typmod < 4 {
			c.CharacterMaxLength, c.NumericPrecision, c.NumericScale = nil, nil, nil
			return
		}
		size := typmod - 4
		if oid == "1043" {
			c.DataType = "VARCHAR"
			c.CharacterMaxLength = &size
		} else {
			precision, scale := size>>16, size&0xffff
			c.DataType = "NUMERIC"
			c.NumericPrecision, c.NumericScale = &precision, &scale
		}
	}
}

// Exclude tables whose rules, triggers or children could turn one grid edit
// into multiple writes. Bind snapshots to the live relation and constraint.
func pgKeySQL(o contract.ObjectRef) string {
	return `SELECT c.oid::bigint,a.attname::text,k.oid::bigint
 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 JOIN pg_catalog.pg_constraint k ON k.conrelid=c.oid
 JOIN pg_catalog.pg_attribute a ON a.attrelid=c.oid AND a.attnum=k.conkey[1]
 WHERE c.relkind='r' AND c.relpersistence='p' AND NOT c.relhassubclass AND NOT c.relhasrules AND NOT c.relhastriggers
 AND k.contype='p' AND k.convalidated AND NOT k.condeferrable AND pg_catalog.array_length(k.conkey,1)=1
 AND a.attnotnull AND NOT a.attisdropped
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute f WHERE f.attrelid=c.oid AND f.attnum>0
 AND NOT f.attisdropped AND (f.atthasdef OR f.atttypid NOT IN (20,21,23,1043,1700)))
 AND n.nspname=` + pgText(o.Schema) + " AND c.relname=" + pgText(o.Name)
}

// Repeat the table and key check in the DML statement itself. A replacement
// between writer preflight and execution must affect zero rows.
func pgWriteGuard(keySQL, relation, constraint string) (string, error) {
	for _, oid := range []string{relation, constraint} {
		if _, err := strconv.ParseUint(oid, 10, 32); err != nil {
			return "", err
		}
	}
	return "EXISTS (" + keySQL + " AND c.oid=" + relation + " AND k.oid=" + constraint + ")", nil
}
