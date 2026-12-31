package dremio

import (
	"context"
	"net"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
	"github.com/nyakang/nyadb/internal/services/jdbcsession"
)

type Provider struct{ Store *driverstore.Store }
type Session struct{ *jdbcsession.Session }

func (p Provider) Open(ctx context.Context, profile connections.Profile, password string) (contract.Session, error) {
	v, err := connections.NormalizeProfile(profile)
	a := v.DremioOptions
	if err != nil || v.ID <= 0 || ctx == nil || v.Kind != connections.Dremio || a.DriverVersion == "" || len(password) > 65536 || !utf8.ValidString(password) || strings.ContainsRune(password, 0) {
		return nil, connections.ErrInvalid
	}
	host := net.JoinHostPort(v.Host, strconv.Itoa(int(v.Port)))
	endpoint := "jdbc:dremio:direct=" + host
	if a.Mode == connections.DremioFlight {
		endpoint = "jdbc:arrow-flight-sql://" + host + "/?useEncryption=false"
	}
	base, err := jdbcsession.Open(ctx, p.Store, jdbcsession.Options{
		ProfileID: v.ID, Kind: v.Kind, DriverVersion: a.DriverVersion, DriverSHA256: a.DriverSHA256,
		DriverDirectory: a.DriverDirectory, DriverClass: a.DriverClass(), ConnectTimeoutSeconds: a.ConnectTimeoutSeconds, QueryTimeoutSeconds: a.QueryTimeoutSeconds,
		ValidSchema: validSchema, UseSQL: func(schema string) string { return "USE " + quote(schema) },
	}, endpoint, v.Username, password)
	if err != nil {
		return nil, err
	}
	return &Session{base}, nil
}
