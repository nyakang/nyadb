package manticore

import (
	"context"
	"database/sql/driver"
	"encoding/json"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func (s *Session) distributedMetadata(ctx context.Context, c driver.Conn, m *contract.TableStructure, sources contract.ResultSet, indexes bool) error {
	if !metadataShape(sources, "Agent", "Type") {
		return contract.ErrUnsupported
	}
	for _, row := range sources.Rows {
		if row[0].Text == "" || row[1].Text == "" {
			return contract.ErrUnsupported
		}
	}
	raw, err := json.Marshal(contract.NativeMetadataObservation{Command: "DESCRIBE " + quote(m.Name), Result: sources})
	if err != nil {
		return err
	}
	m.Definitions = append(m.Definitions, contract.Definition{Name: m.Name, Kind: "manticore_sources", SQL: string(raw)})
	ddl, err := read(ctx, c, "SHOW CREATE TABLE "+quote(m.Name), 0, nil, nil)
	if err != nil {
		return err
	}
	if len(ddl.Truncation) != 0 || len(ddl.Rows) != 1 || len(ddl.Rows[0]) != 2 || ddl.Rows[0][0].Text != m.Name {
		return contract.ErrUnsupported
	}
	m.Definition = ddl.Rows[0][1].Text
	if indexes {
		observation, err := s.indexObservation(ctx, c, m.Object)
		if err != nil {
			return err
		}
		m.Definitions = append(m.Definitions, observation)
	}
	// Sources are not stored-row fields. Only actual data queries can describe
	// the columns visible for a particular distributed request.
	return nil
}
