package firebird

import (
	"context"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
)

// Open resolves only the original explicit package selection. Opening a profile
// never installs a driver, selects a newer package or replays a document.
func (p Provider) Open(ctx context.Context, profile connections.Profile, password string) (contract.Session, error) {
	if ctx == nil || profile.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	profile, err := connections.NormalizeProfile(profile)
	if err != nil || profile.Kind != connections.Firebird {
		return nil, connections.ErrInvalid
	}
	a := profile.FirebirdOptions
	if a.DriverVersion == "" || a.DriverSHA256 == "" {
		return nil, ErrManagedDriver
	}
	config, err := connections.FirebirdProfileManagedConfig(profile)
	if err != nil {
		return nil, err
	}
	if p.Store == nil {
		if a.DriverDirectory == "" {
			p.Store, err = driverstore.Default()
		} else {
			p.Store, err = driverstore.New(a.DriverDirectory)
		}
		if err != nil {
			return nil, ErrManagedDriver
		}
	}
	session, err := p.OpenManaged(ctx, profile.ID, config, password)
	if err != nil {
		return nil, err
	}
	return session, nil
}
