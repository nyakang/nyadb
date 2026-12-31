package db2

import (
	"context"
	"strconv"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

// COLNAMES uses + and - as delimiters even for quoted identifiers. Read one
// catalog row per position, including expressions and non-key INCLUDE columns.
func (s *Session) indexes(ctx context.Context, o contract.ObjectRef, columns map[string]bool) ([]contract.StructureIndex, error) {
	sql := `SELECT i.indschema,i.indname,i.uniquerule,i.indextype,VARCHAR(i.colcount),
 VARCHAR(c.colseq),c.colorder,c.colname,c.virtual,c.text
 FROM syscat.indexes i LEFT JOIN syscat.indexcoluse c
 ON c.indschema=i.indschema AND c.indname=i.indname
 WHERE i.tabschema=` + literal(o.Schema) + " AND i.tabname=" + literal(o.Name) + " ORDER BY i.indschema,i.indname,c.colseq"
	set, err := s.dataQuery(ctx, sql, 10000)
	if err != nil {
		return nil, err
	}
	if len(set.Columns) != 10 {
		return nil, agentbridge.ErrProtocol
	}
	var out []contract.StructureIndex
	for rows := set.Rows; len(rows) > 0; {
		head := rows[0]
		for _, v := range head[:5] {
			if v.Kind != contract.Text || v.Truncated || !sqltext.ValidName(v.Text) {
				return nil, agentbridge.ErrProtocol
			}
		}
		idx := contract.StructureIndex{Schema: head[0].Text, Name: head[1].Text, Type: strings.TrimSpace(head[3].Text)}
		switch head[2].Text {
		case "P":
			idx.Primary, idx.Unique = true, true
		case "U":
			idx.Unique = true
		case "D":
		default:
			return nil, contract.ErrUnsupported
		}
		count, e := strconv.Atoi(head[4].Text)
		if e != nil || count < 1 || count > len(rows) {
			return nil, agentbridge.ErrProtocol
		}
		for i, r := range rows[:count] {
			for j, v := range r[:9] {
				if v.Kind != contract.Text || v.Truncated || !sqltext.ValidName(v.Text) || j < 5 && head[j].Text != v.Text {
					return nil, agentbridge.ErrProtocol
				}
			}
			if r[5].Text != strconv.Itoa(i+1) {
				return nil, agentbridge.ErrProtocol
			}
			col := contract.StructureIndexColumn{Position: int64(i + 1)}
			switch r[6].Text {
			case "A":
				col.Direction = "ASC"
			case "D":
				col.Direction = "DESC"
			case "R":
				col.Direction = "RANDOM"
			case "I":
				col.Included = true
			default:
				return nil, contract.ErrUnsupported
			}
			switch r[8].Text {
			case "N":
				col.Name = r[7].Text
				if !columns[col.Name] {
					return nil, contract.ErrUnsupported
				}
			case "S":
				if r[9].Kind != contract.Text || r[9].Truncated || strings.TrimSpace(r[9].Text) == "" {
					return nil, agentbridge.ErrProtocol
				}
				col.Expression = r[9].Text
			default:
				return nil, contract.ErrUnsupported
			}
			idx.Columns = append(idx.Columns, col)
		}
		out = append(out, idx)
		rows = rows[count:]
	}
	return out, nil
}
