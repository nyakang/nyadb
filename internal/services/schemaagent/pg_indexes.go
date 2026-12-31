package schemaagent

import (
	"context"
	"strconv"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

// The JDBC and native index lists expose different subsets of a key. Join
// each index attribute to its table column by number. Zero identifies an
// expression, which must be deparsed by the database instead.
func (s *Session) pgIndexes(ctx context.Context, t *contract.TableStructure) error {
	o := t.Object
	sql := `SELECT ns.nspname::text, ic.relname::text, am.amname::text,
 CASE WHEN i.indisprimary THEN 'P' WHEN i.indisunique THEN 'U' ELSE 'N' END,
 i.indnatts::text, p.attnum::text,
 CASE WHEN p.attnum>i.indnkeyatts THEN 'INCLUDE'
 WHEN am.amname NOT IN ('btree','ubtree') THEN 'UNORDERED'
 WHEN (i.indoption[p.attnum-1] & 1)=1 THEN 'DESC' ELSE 'ASC' END,
 CASE WHEN i.indkey[p.attnum-1]=0 THEN 'EXPR' ELSE 'COL' END,
 CASE WHEN i.indkey[p.attnum-1]=0 THEN pg_catalog.pg_get_indexdef(i.indexrelid,p.attnum::int,true) ELSE a.attname::text END
 FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class c ON c.oid=i.indrelid
 JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 JOIN pg_catalog.pg_class ic ON ic.oid=i.indexrelid
 JOIN pg_catalog.pg_namespace ns ON ns.oid=ic.relnamespace
 JOIN pg_catalog.pg_am am ON am.oid=ic.relam
 LEFT JOIN pg_catalog.pg_attribute p ON p.attrelid=ic.oid AND p.attnum>0 AND NOT p.attisdropped
 LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid=c.oid AND a.attnum=i.indkey[p.attnum-1] AND NOT a.attisdropped
 WHERE n.nspname=` + pgText(o.Schema) + " AND c.relname=" + pgText(o.Name) + " ORDER BY i.indisprimary DESC,ic.relname,p.attnum"
	set, err := s.dataQuery(ctx, sql, 10000)
	if err != nil {
		return err
	}
	if len(set.Columns) != 9 {
		return agentbridge.ErrProtocol
	}
	for rows := set.Rows; len(rows) > 0; {
		head := rows[0]
		count, e := strconv.Atoi(head[4].Text)
		if e != nil || count < 1 || count > len(rows) || head[0].Text != o.Schema || !sqltext.ValidName(head[1].Text) || !sqltext.ValidName(head[2].Text) {
			return agentbridge.ErrProtocol
		}
		idx := contract.StructureIndex{Schema: o.Schema, Name: head[1].Text, Type: head[2].Text}
		switch head[3].Text {
		case "P":
			idx.Primary, idx.Unique = true, true
		case "U":
			idx.Unique = true
		case "N":
		default:
			return agentbridge.ErrProtocol
		}
		for pos, r := range rows[:count] {
			for j, v := range r {
				if v.Kind != contract.Text || v.Truncated || v.Text == "" || j < 5 && v.Text != head[j].Text {
					return agentbridge.ErrProtocol
				}
			}
			if r[5].Text != strconv.Itoa(pos+1) {
				return agentbridge.ErrProtocol
			}
			col := contract.StructureIndexColumn{Position: int64(pos + 1)}
			switch r[6].Text {
			case "ASC", "DESC":
				col.Direction = r[6].Text
			case "INCLUDE":
				col.Included = true
			case "UNORDERED":
			default:
				return agentbridge.ErrProtocol
			}
			switch r[7].Text {
			case "EXPR":
				if col.Included || strings.TrimSpace(r[8].Text) == "" {
					return agentbridge.ErrProtocol
				}
				col.Expression = r[8].Text
			case "COL":
				for _, c := range t.Columns {
					if s.pgColumnMatches(r[8].Text, c.Name) {
						if col.Name != "" {
							return agentbridge.ErrProtocol
						}
						col.Name = c.Name
					}
				}
				if col.Name == "" {
					return agentbridge.ErrProtocol
				}
			default:
				return agentbridge.ErrProtocol
			}
			idx.Columns = append(idx.Columns, col)
		}
		t.Indexes = append(t.Indexes, idx)
		rows = rows[count:]
	}
	return nil
}
