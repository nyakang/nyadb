package connections_test

import (
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestKyuubiProfileAndURI(t *testing.T) {
	p, err := connections.Defaults(connections.Kyuubi)
	if err != nil || p.Port != 10009 || p.Database != "default" || p.TLSMode != "disable" || p.Username != "" {
		t.Fatal("defaults", err)
	}
	d, ok := connections.Describe(p.Kind)
	if !ok || !p.Kind.IsHiveServer2() || d.DefaultPort != p.Port || !d.Capabilities.Query || !d.Capabilities.Metadata || !d.Capabilities.Count || d.Capabilities.EditableTables {
		t.Fatal("capabilities", d)
	}
	for _, tc := range []struct{ uri, database, tls string }{
		{"kyuubi://kyuubi@127.0.0.1?auth=NONE", "default", "disable"},
		{"kyuubis://kyuubi@127.0.0.1/analytics", "analytics", "verify-full"},
	} {
		parsed, err := connections.ParseURI(tc.uri)
		p := parsed.Profile
		if err != nil || p.Kind != connections.Kyuubi || p.Port != 10009 || p.Username != "kyuubi" || p.Database != tc.database || p.TLSMode != tc.tls {
			t.Fatal(tc.uri, err)
		}
	}
	for _, uri := range []string{"kyuubi://localhost/dev%3Bselect", "kyuubi://localhost/dev%20test", "kyuubi://localhost?auth=LDAP", "kyuubi://localhost?auth=NONE&auth=NONE", "kyuubis://localhost?sslmode=disable"} {
		if _, err := connections.ParseURI(uri); err == nil {
			t.Fatal("unexpectedly accepted", uri)
		}
	}
}
