package firebird

import (
	"context"
	"fmt"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
)

// Read settings in the original metadata snapshot. GEN_ID and NEXT VALUE FOR
// read mutable state outside that snapshot and must never supply these values.
func (s *Session) sequences(ctx context.Context, original *ManagedSession, n contract.NamespaceRef) ([]contract.DBObject, error) {
	rows, err := s.catalogRows(ctx, original, `SELECT TRIM(TRAILING FROM RDB$GENERATOR_NAME) AS "NAME",
RDB$INITIAL_VALUE AS "START",RDB$GENERATOR_INCREMENT AS "INCREMENT",RDB$DESCRIPTION AS "DESCRIPTION"
FROM RDB$GENERATORS WHERE COALESCE(RDB$SYSTEM_FLAG,0)=0 ORDER BY RDB$GENERATOR_NAME`)
	if err != nil {
		return nil, err
	}
	var out []contract.DBObject
	seen := map[string]bool{}
	for _, row := range rows {
		name := row.text("NAME")
		start, startErr := row.number("START")
		increment, incrementErr := row.number("INCREMENT")
		if !sqltext.ValidName(name) || seen[name] || startErr != nil || incrementErr != nil || increment == 0 {
			return nil, contract.ErrUnsupported
		}
		seen[name] = true
		quoted, err := sqltext.Identifier(name, false)
		if err != nil {
			return nil, err
		}
		out = append(out, contract.DBObject{
			Ref: n.Object("sequence", name), Name: name, Kind: "序列", Engine: "Firebird", Comment: row.text("DESCRIPTION"),
			Definition: fmt.Sprintf("CREATE SEQUENCE %s START WITH %d INCREMENT BY %d;", quoted, start, increment),
			Sequence: &contract.SequenceInfo{DataType: "BIGINT", Start: start, Increment: increment,
				Unavailable: contract.SequenceMinimum | contract.SequenceMaximum | contract.SequenceCache | contract.SequenceCycle},
		})
	}
	return out, nil
}
