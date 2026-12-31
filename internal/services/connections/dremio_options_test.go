package connections_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestDremioDirectURIs(t *testing.T) {
	legacy, err := connections.ParseURI("jdbc:dremio:direct=localhost")
	if err != nil || legacy.Profile.Port != 31010 || legacy.Profile.DremioOptions.Mode != connections.DremioLegacy || legacy.Profile.Username != "" {
		t.Fatal("legacy draft", err)
	}
	if _, err = connections.NormalizeProfile(legacy.Profile); err == nil {
		t.Fatal("missing username accepted")
	}
	flight, err := connections.ParseURI("jdbc:arrow-flight-sql://user:secret%40value@[::1]/?useEncryption=false")
	if err != nil || flight.Profile.Port != 32010 || flight.Profile.Host != "::1" || flight.Profile.Database != "DREMIO" || flight.Profile.DremioOptions.Mode != connections.DremioFlight || flight.Password != "secret@value" {
		t.Fatal("Flight URI", err)
	}
	raw, err := json.Marshal(flight)
	if err != nil || strings.Contains(string(raw), "secret@value") {
		t.Fatal("credential escaped profile")
	}
	for _, raw := range []string{"jdbc:dremio:zk=host", "jdbc:dremio:direct=host;ssl=true", "dremio://host,other", "dremio://user@host:0", "dremio://host/schema", "jdbc:arrow-flight-sql://host", "arrow-flight-sql://host?useEncryption=true", "arrow-flight-sql://host?useEncryption=false&useEncryption=true", "dremio://host?driver=/tmp"} {
		if _, err := connections.ParseURI(raw); err == nil {
			t.Fatal("accepted unsupported endpoint", raw)
		}
	}
	p := flight.Profile
	for i, change := range []func(*connections.Profile){
		func(p *connections.Profile) { p.DremioOptions.Mode = "unknown" },
		func(p *connections.Profile) { p.DremioOptions.DriverVersion = "18.3.0" },
		func(p *connections.Profile) { p.DremioOptions.DriverDirectory = "relative" },
		func(p *connections.Profile) { p.DremioOptions.QueryTimeoutSeconds = 3601 },
		func(p *connections.Profile) { p.TLSMode = "require" },
		func(p *connections.Profile) { p.Database = "other" },
		func(p *connections.Profile) { p.Kind = connections.MySQL },
	} {
		v := p
		change(&v)
		if _, err := connections.NormalizeProfile(v); err == nil {
			t.Fatal("invalid options", i)
		}
	}
}
