package schemaagent

import (
	"context"
	"strconv"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// The JDBC agent caches list_tables for ten seconds, even across changes
// made by another physical lease. Resolve current owners and kinds directly.
func (s *Session) gbase8sBrowse(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	set, err := s.dataQuery(ctx, `SELECT t.tabname,t.tabtype,c.comments FROM systables t
 LEFT JOIN syscomms c ON c.tabid=t.tabid WHERE t.tabid>=100 AND t.tabtype IN ('T','V')
 AND NOT EXISTS (SELECT 1 FROM systables x WHERE x.tabname=t.tabname AND x.tabid<>t.tabid)
 AND t.owner=`+literal(n.Schema)+" ORDER BY t.tabname", 10000)
	if err != nil {
		return nil, err
	}
	if len(set.Columns) != 3 {
		return nil, agentbridge.ErrProtocol
	}
	seen := map[string]bool{}
	var out []contract.DBObject
	for _, row := range set.Rows {
		name := row[0].Text
		if row[0].Truncated || !sqltext.ValidName(name) || seen[name] {
			return nil, agentbridge.ErrProtocol
		}
		seen[name] = true
		kind, label := "table", "表"
		if row[1].Text == "V" {
			kind, label = "view", "视图"
		} else if row[1].Text != "T" {
			return nil, agentbridge.ErrProtocol
		}
		out = append(out, contract.DBObject{Ref: n.Object(kind, name), Name: name, Kind: label, Engine: s.desc.Label, Comment: row[2].Text})
	}
	return out, nil
}

func (s *Session) ident(name string) string {
	if s.desc.Kind == connections.GBase8s {
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	}
	return quote(name)
}

// The JDBC column flag alone does not report enforcement. For this grid
// use only a single-column primary key with both catalog states enabled.
func gbase8sKeySQL(o contract.ObjectRef) string {
	return `SELECT t.tabid::int,a.colname,c.constrid::int FROM systables t
 JOIN sysconstraints c ON c.tabid=t.tabid
 JOIN sysindexes i ON i.tabid=t.tabid AND c.idxname=i.idxname
 JOIN syscolumns a ON a.tabid=t.tabid AND a.colno=i.part1
 JOIN sysobjstate k ON k.tabid=t.tabid AND k.objtype='C' AND k.name=c.constrname
 JOIN sysobjstate x ON x.tabid=t.tabid AND x.objtype='I' AND x.name=i.idxname
 WHERE c.constrtype='P' AND i.part2=0 AND i.idxtype='U' AND k.state='E' AND x.state='E'
 AND NOT EXISTS (SELECT 1 FROM systables y WHERE y.tabname=t.tabname AND y.tabid<>t.tabid)
 AND t.tabtype='T' AND t.owner=` + literal(o.Schema) + " AND t.tabname=" + literal(o.Name)
}

func (s *Session) gbase8sColumns(ctx context.Context, t *contract.TableStructure) error {
	key := ""
	if t.Object.Kind == "table" {
		set, err := s.dataQuery(ctx, gbase8sKeySQL(t.Object), 1)
		if err != nil {
			return err
		}
		if len(set.Columns) != 3 {
			return agentbridge.ErrProtocol
		}
		if len(set.Rows) == 1 {
			key = set.Rows[0][1].Text
		}
	}
	for i := range t.Columns {
		c := &t.Columns[i]
		if c.Name != key {
			c.Key = ""
		}
		if c.DataType == "SERIAL" {
			c.Generated = true
			c.DataType = "INTEGER"
		}
	}
	return nil
}

func gbase8sGuard(sql, table, key string) (string, error) {
	for _, id := range []string{table, key} {
		if _, err := strconv.ParseUint(id, 10, 31); err != nil {
			return "", err
		}
	}
	return "EXISTS (" + sql + " AND t.tabid=" + table + " AND c.constrid=" + key + ")", nil
}
