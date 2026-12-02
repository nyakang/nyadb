package influxdb3

import (
	"context"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func OpenSession(ctx context.Context, p connections.Profile, secret string) (contract.Session, error) {
	p, e := connections.NormalizeProfile(p)
	if e != nil {
		return nil, e
	}
	if p.Kind != connections.InfluxDB3 || p.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	cfg, e := connections.InfluxDB3ProfileConfig(p)
	if e != nil {
		return nil, e
	}
	session, err := OpenScopedSession(ctx, p.ID, cfg, secret)
	if err != nil {
		return nil, err
	}
	return session, nil
}
