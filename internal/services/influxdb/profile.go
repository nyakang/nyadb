package influxdb

import (
	"context"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// OpenSession captures the saved native mode. It never detects a query language
// from text or substitutes a bucket for an InfluxQL DBRP database.
func OpenSession(ctx context.Context, p connections.Profile, secret string) (contract.Session, error) {
	p, err := connections.NormalizeProfile(p)
	if err != nil {
		return nil, err
	}
	if p.Kind != connections.InfluxDB || p.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	cfg, err := connections.InfluxDBProfileConfig(p)
	if err != nil {
		return nil, err
	}
	session, err := OpenScopedSession(ctx, p.ID, cfg, secret, p.InfluxDBOptions.Language)
	if err != nil {
		return nil, err
	}
	return session, nil
}
