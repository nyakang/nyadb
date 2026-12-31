package schemaagent

import (
	"context"
	"strconv"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

func pgForeignAction(code string) string {
	switch code {
	case "a":
		return "NO ACTION"
	case "r":
		return "RESTRICT"
	case "c":
		return "CASCADE"
	case "n":
		return "SET NULL"
	case "d":
		return "SET DEFAULT"
	}
	return ""
}

// list_foreign_keys omits the referenced schema and actions on some agents.
// Pair attributes by constraint ordinal, including references to a unique key
// whose column order differs from the order in the REFERENCES clause.
func (s *Session) pgForeignKeys(ctx context.Context, t *contract.TableStructure) error {
	o := t.Object
	sql := `SELECT k.conname::text, rn.nspname::text, rc.relname::text,
 k.confupdtype::text,k.confdeltype::text,pg_catalog.array_length(k.conkey,1)::text,
 k.ord::text, a.attname::text, b.attname::text
 FROM (SELECT f.conname,f.conrelid,f.confrelid,f.conkey,f.confkey,f.confupdtype,f.confdeltype,
 pg_catalog.generate_subscripts(f.conkey,1) AS ord
 FROM pg_catalog.pg_constraint f
 JOIN pg_catalog.pg_class c ON c.oid=f.conrelid
 JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 WHERE f.contype='f' AND n.nspname=` + pgText(o.Schema) + " AND c.relname=" + pgText(o.Name) + `) k
 LEFT JOIN pg_catalog.pg_class rc ON rc.oid=k.confrelid
 LEFT JOIN pg_catalog.pg_namespace rn ON rn.oid=rc.relnamespace
 LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid=k.conrelid AND a.attnum=k.conkey[k.ord] AND NOT a.attisdropped
 LEFT JOIN pg_catalog.pg_attribute b ON b.attrelid=k.confrelid AND b.attnum=k.confkey[k.ord] AND NOT b.attisdropped
 ORDER BY k.conname,k.ord`
	set, err := s.dataQuery(ctx, sql, 10000)
	if err != nil {
		return err
	}
	if len(set.Columns) != 9 {
		return agentbridge.ErrProtocol
	}
	seen := map[string]bool{}
	remaining := 0
	var header [6]string
	for _, r := range set.Rows {
		for _, v := range r {
			if v.Kind != contract.Text || v.Truncated || !sqltext.ValidName(v.Text) {
				return agentbridge.ErrProtocol
			}
		}
		fields := [6]string{r[0].Text, r[1].Text, r[2].Text, r[3].Text, r[4].Text, r[5].Text}
		if remaining == 0 {
			count, e := strconv.Atoi(fields[5])
			if e != nil || count < 1 || count > len(t.Columns) || seen[fields[0]] {
				return agentbridge.ErrProtocol
			}
			seen[fields[0]] = true
			header, remaining = fields, count
			t.ForeignKeys = append(t.ForeignKeys, contract.StructureForeignKey{Name: fields[0], ReferencedDatabase: o.Catalog + " / " + fields[1], ReferencedTable: fields[2], OnUpdate: pgForeignAction(fields[3]), OnDelete: pgForeignAction(fields[4])})
		}
		key := &t.ForeignKeys[len(t.ForeignKeys)-1]
		pos := len(key.Columns) + 1
		if fields != header || key.OnUpdate == "" || key.OnDelete == "" || r[6].Text != strconv.Itoa(pos) {
			return agentbridge.ErrProtocol
		}
		var from string
		for _, c := range t.Columns {
			if s.pgColumnMatches(r[7].Text, c.Name) {
				if from != "" {
					return agentbridge.ErrProtocol
				}
				from = c.Name
			}
		}
		if from == "" {
			return agentbridge.ErrProtocol
		}
		key.Columns = append(key.Columns, contract.StructureForeignKeyColumn{Name: from, ReferencedName: r[8].Text, Position: int64(pos)})
		remaining--
	}
	if remaining != 0 {
		return agentbridge.ErrProtocol
	}
	return nil
}
