package connections_test

import (
	"errors"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestTursoNativeProfileAndURIIdentity(t *testing.T) {
	u, err := connections.ParseURI("turso://token-user:original%3Asecret@127.0.0.1:8089?query_timeout=120&connect_timeout=7&read_only=true")
	if err != nil || u.Password != "original:secret" || u.Profile.Kind != connections.Turso || u.Profile.Port != 8089 || u.Profile.TLSMode != "disable" || !u.Profile.TursoOptions.ReadOnly || u.Profile.TursoOptions.QueryTimeoutSeconds != 120 {
		t.Fatalf("Turso profile changed: %v %+v", err, u.Profile)
	}
	d, _ := connections.Describe(connections.Turso)
	if d.DefaultPort != 443 || d.Dialect != "sqlite" || !d.Capabilities.Query || !d.Capabilities.Metadata || !d.Capabilities.EditableTables {
		t.Fatal("Turso semantics changed unexpectedly")
	}
	for _, raw := range []string{"turso://host/other", "turso://host:0", "turso://host?password=secret", "turso://host?query_timeout=0", "turso://host?query_timeout=1&query_timeout=2", "turso://host?read_only=1", "turso://host?api_path=relative"} {
		if _, e := connections.ParseURI(raw); e == nil {
			t.Fatal("unsupported Turso URI admitted", raw)
		}
	}
	p, _ := connections.Defaults(connections.PostgreSQL)
	p.TursoOptions = u.Profile.TursoOptions
	if _, err = connections.NormalizeProfile(p); !errors.Is(err, connections.ErrInvalid) {
		t.Fatal("foreign Turso options admitted", err)
	}
}
