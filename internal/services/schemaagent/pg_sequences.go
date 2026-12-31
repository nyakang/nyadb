package schemaagent

import (
	"context"
	"fmt"
	"math/big"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// Sequence settings must be read without calling nextval or changing is_called.
// Use text for the entire numeric path. GBase and Vastbase LARGE SEQUENCE
// values can exceed int64, even for the start value.
func (s *Session) pgSequences(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	cache := "(pg_catalog.pg_sequence_last_value(c.oid)).cache_value"
	kinds := "('S','L')"
	if s.desc.Kind == connections.HighGo {
		cache = "(pg_catalog.pg_sequence_parameters(c.oid)).cache_size"
		kinds = "('S')"
	}
	// HighGo may reorder WHERE predicates. A privilege check on a table OID
	// raises SQLSTATE 42809, so guard the call itself with CASE.
	sql := `SELECT c.relname::text,c.relkind::text,s.data_type::text,
 (pg_catalog.pg_sequence_parameters(c.oid)).start_value::text,
 (pg_catalog.pg_sequence_parameters(c.oid)).increment::text,
 (pg_catalog.pg_sequence_parameters(c.oid)).minimum_value::text,
 (pg_catalog.pg_sequence_parameters(c.oid)).maximum_value::text,
 ` + cache + `::text,
 CASE WHEN (pg_catalog.pg_sequence_parameters(c.oid)).cycle_option THEN 'CYCLE' ELSE 'NO CYCLE' END
 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 JOIN information_schema.sequences s ON s.sequence_schema=n.nspname AND s.sequence_name=c.relname
 WHERE pg_catalog.has_schema_privilege(n.oid,'USAGE')
 AND CASE WHEN c.relkind IN ` + kinds + ` THEN pg_catalog.has_sequence_privilege(c.oid,'SELECT') ELSE false END
 AND n.nspname=` + pgText(n.Schema) + " ORDER BY 1"
	set, err := s.dataQuery(ctx, sql, 10000)
	if err != nil {
		return nil, err
	}
	if len(set.Columns) != 9 {
		return nil, agentbridge.ErrProtocol
	}
	out := make([]contract.DBObject, 0, len(set.Rows))
	seen := map[string]bool{}
	for _, r := range set.Rows {
		for _, v := range r {
			if v.Kind != contract.Text || v.Truncated || v.Text == "" {
				return nil, agentbridge.ErrProtocol
			}
		}
		name, large := r[0].Text, r[1].Text == "L"
		if !sqltext.ValidName(name) || seen[name] || (!large && r[1].Text != "S") || (r[8].Text != "CYCLE" && r[8].Text != "NO CYCLE") {
			return nil, agentbridge.ErrProtocol
		}
		seen[name] = true
		seq := &contract.SequenceInfo{DataType: r[2].Text, Cycle: r[8].Text == "CYCLE"}
		ddl := "CREATE SEQUENCE "
		if large {
			ddl = "CREATE LARGE SEQUENCE "
		}
		ddl += quote(n.Schema) + "." + quote(name)
		if s.desc.Kind == connections.HighGo {
			switch seq.DataType {
			case "smallint", "integer", "bigint":
				ddl += "\n AS " + seq.DataType
			default:
				return nil, agentbridge.ErrProtocol
			}
		}
		fields := []struct {
			value *int64
			wide  *string
		}{
			{&seq.Start, &seq.WideStart},
			{&seq.Increment, &seq.WideIncrement},
			{&seq.Min, &seq.WideMin},
			{&seq.Max, &seq.WideMax},
			{&seq.Cache, &seq.WideCache},
		}
		for i, f := range fields {
			raw := r[i+3].Text
			if len(raw) > 40 {
				return nil, agentbridge.ErrProtocol
			}
			v, ok := new(big.Int).SetString(raw, 10)
			if !ok || v.String() != raw {
				return nil, agentbridge.ErrProtocol
			}
			if v.IsInt64() {
				*f.value = v.Int64()
			} else if large {
				*f.wide = raw
			} else {
				return nil, agentbridge.ErrProtocol
			}
		}
		ddl += fmt.Sprintf("\n INCREMENT BY %s\n MINVALUE %s\n MAXVALUE %s\n START WITH %s\n CACHE %s\n %s;", r[4].Text, r[5].Text, r[6].Text, r[3].Text, r[7].Text, r[8].Text)
		out = append(out, contract.DBObject{Ref: n.Object("sequence", name), Name: name, Kind: "序列", Engine: s.desc.Label, Sequence: seq, Definition: ddl})
	}
	return out, nil
}
