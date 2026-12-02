package victoriametrics

import (
	"context"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// OpenSession binds the saved non-secret policy to separately supplied
// credentials. Public runtime registration is a separate integration step.
func OpenSession(ctx context.Context, p connections.Profile, secret string) (contract.Session, error) {
	p, err := connections.NormalizeProfile(p)
	if err != nil {
		return nil, err
	}
	if p.Kind != connections.VictoriaMetrics || p.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	cfg, err := connections.VictoriaMetricsProfileConfig(p)
	if err != nil {
		return nil, err
	}
	session, err := OpenScopedSession(ctx, p.ID, cfg, secret)
	if err != nil {
		return nil, err
	}
	return session, nil
}
