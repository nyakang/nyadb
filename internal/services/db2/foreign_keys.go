package db2

import (
	"context"
	"strconv"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

func db2Rule(code string) string {
	switch code {
	case "A":
		return "NO ACTION"
	case "R":
		return "RESTRICT"
	case "C":
		return "CASCADE"
	case "N":
		return "SET NULL"
	}
	return ""
}

// Match both constraint owners and the ordinal in each key. Splitting the
// catalog's FK_COLNAMES/PK_COLNAMES loses spaces in delimited identifiers.
func (s *Session) foreignKeys(ctx context.Context, o contract.ObjectRef, columns map[string]bool) ([]contract.StructureForeignKey, error) {
	sql := `SELECT r.constname,r.reftabschema,r.reftabname,r.deleterule,r.updaterule,
 varchar(r.colcount),varchar(f.colseq),f.colname,p.colname
 FROM syscat.references r
 LEFT JOIN syscat.keycoluse f ON f.tabschema=r.tabschema AND f.tabname=r.tabname AND f.constname=r.constname
 LEFT JOIN syscat.keycoluse p ON p.tabschema=r.reftabschema AND p.tabname=r.reftabname AND p.constname=r.refkeyname AND p.colseq=f.colseq
 WHERE r.tabschema=` + literal(o.Schema) + " AND r.tabname=" + literal(o.Name) + " ORDER BY r.constname,f.colseq"
	set, err := s.dataQuery(ctx, sql, 10000)
	if err != nil {
		return nil, err
	}
	if len(set.Columns) != 9 {
		return nil, agentbridge.ErrProtocol
	}
	var keys []contract.StructureForeignKey
	seen := map[string]bool{}
	var header [6]string
	remaining := 0
	for _, r := range set.Rows {
		for _, v := range r {
			if v.Kind != contract.Text || v.Truncated || !sqltext.ValidName(v.Text) {
				return nil, agentbridge.ErrProtocol
			}
		}
		fields := [6]string{r[0].Text, r[1].Text, r[2].Text, r[3].Text, r[4].Text, r[5].Text}
		name := r[0].Text
		count, e := strconv.Atoi(r[5].Text)
		if e != nil || count < 1 || count > len(columns) || !columns[r[7].Text] {
			return nil, agentbridge.ErrProtocol
		}
		if remaining == 0 {
			if seen[name] {
				return nil, agentbridge.ErrProtocol
			}
			seen[name] = true
			keys = append(keys, contract.StructureForeignKey{Name: name, ReferencedDatabase: r[1].Text, ReferencedTable: r[2].Text, OnDelete: db2Rule(r[3].Text), OnUpdate: db2Rule(r[4].Text)})
			header = fields
			remaining = count
		}
		key := &keys[len(keys)-1]
		pos := len(key.Columns) + 1
		if header != fields || key.OnDelete == "" || key.OnUpdate == "" || strconv.Itoa(pos) != r[6].Text {
			return nil, agentbridge.ErrProtocol
		}
		key.Columns = append(key.Columns, contract.StructureForeignKeyColumn{Name: r[7].Text, ReferencedName: r[8].Text, Position: int64(pos)})
		remaining--
	}
	if remaining != 0 {
		return nil, agentbridge.ErrProtocol
	}
	return keys, nil
}
