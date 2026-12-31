package db2

import (
	"context"
	"fmt"
	"strconv"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

// SYSCAT.SEQUENCES includes internal identity generators and aliases. Only
// standalone sequences have settings that can be reconstructed independently.
// Fetch exact numeric strings. JCC may otherwise coerce a DECIMAL(31,0).
func (s *Session) sequences(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	sql := `SELECT S.SEQNAME,D.TYPENAME,VARCHAR(S.PRECISION),
 RTRIM(VARCHAR(S.START),'.'),RTRIM(VARCHAR(S.INCREMENT),'.'),
 RTRIM(VARCHAR(S.MINVALUE),'.'),RTRIM(VARCHAR(S.MAXVALUE),'.'),
 VARCHAR(S.CACHE),S.CYCLE,S.ORDER
 FROM SYSCAT.SEQUENCES S JOIN SYSCAT.DATATYPES D ON D.TYPEID=S.DATATYPEID
 WHERE S.SEQTYPE='S' AND D.TYPESCHEMA='SYSIBM' AND S.SEQSCHEMA=` + literal(n.Schema) + " ORDER BY S.SEQNAME"
	set, err := s.dataQuery(ctx, sql, 10000)
	if err != nil {
		return nil, err
	}
	if len(set.Columns) != 10 {
		return nil, agentbridge.ErrProtocol
	}
	out := make([]contract.DBObject, 0, len(set.Rows))
	seen := map[string]bool{}
	for _, r := range set.Rows {
		for _, v := range r {
			if v.Kind != contract.Text || v.Text == "" || v.Truncated {
				return nil, agentbridge.ErrProtocol
			}
		}
		name, typ := r[0].Text, r[1].Text
		if !sqltext.ValidName(name) || seen[name] || r[8].Text != "Y" && r[8].Text != "N" || r[9].Text != "Y" && r[9].Text != "N" {
			return nil, agentbridge.ErrProtocol
		}
		seen[name] = true
		switch typ {
		case "SMALLINT", "INTEGER", "BIGINT":
		case "DECIMAL":
			precision, err := strconv.Atoi(r[2].Text)
			if err != nil || precision < 1 || precision > 31 {
				return nil, agentbridge.ErrProtocol
			}
			typ = fmt.Sprintf("DECIMAL(%d,0)", precision)
		default:
			return nil, contract.ErrUnsupported
		}
		seq, ok := contract.ParseSequenceSettings(r[3].Text, r[4].Text, r[5].Text, r[6].Text, r[7].Text, r[1].Text == "DECIMAL")
		if !ok {
			return nil, agentbridge.ErrProtocol
		}
		seq.DataType, seq.Cycle = typ, r[8].Text == "Y"
		cycle, cache, order := "NO CYCLE", "CACHE "+r[7].Text, "NO ORDER"
		if seq.Cycle {
			cycle = "CYCLE"
		}
		if r[9].Text == "Y" {
			order = "ORDER"
		}
		// Db2 represents NO CACHE with a catalog value of one.
		if seq.Cache == 1 {
			cache = "NO CACHE"
			seq.Unavailable |= contract.SequenceCache
		}
		ref := n.Object("sequence", name)
		definition := fmt.Sprintf("CREATE SEQUENCE %s AS %s\n START WITH %s\n INCREMENT BY %s\n MINVALUE %s\n MAXVALUE %s\n %s\n %s\n %s;", qualified(ref), typ, r[3].Text, r[4].Text, r[5].Text, r[6].Text, cycle, cache, order)
		out = append(out, contract.DBObject{Ref: ref, Name: name, Kind: "序列", Engine: "Db2", Sequence: seq, Definition: definition})
	}
	return out, nil
}
