package connections_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestFirebirdPublicURIRetainsOriginalServerTargetAndRejectsAmbiguity(t *testing.T) {
	digest := strings.Repeat("a", 64)
	for _, test := range []struct{ uri, database string }{
		{"firebird://u:temporary%20secret@localhost//var/lib/firebird/%E7%8C%AB.fdb", "/var/lib/firebird/猫.fdb"},
		{"jdbc:firebirdsql://u:temporary%20secret@[::1]:3051/C:%5Cdata%5Coriginal.fdb", "C:\\data\\original.fdb"},
		{"firebird://u:temporary%20secret@localhost/original_alias", "original_alias"},
	} {
		got, e := connections.ParseURI(test.uri + "?charSet=GBK&dataCharset=BIG5&sqlDialect=1&roleName=%22Mixed%20Role%22&driver_version=typed5&driver_sha256=" + digest)
		if e != nil || got.Profile.Database != test.database || got.Password != "temporary secret" || got.Profile.FirebirdOptions.SQLDialect != 1 || got.Profile.FirebirdOptions.Charset != "GBK" || got.Profile.FirebirdOptions.Role != `"Mixed Role"` {
			t.Fatal("original target changed", e)
		}
		cfg, e := connections.FirebirdProfileManagedConfig(got.Profile)
		if e != nil || cfg.Database != test.database || cfg.DataCharset != "BIG5" || cfg.DriverSHA256 != digest {
			t.Fatal("profile-to-adapter target changed", e)
		}
		raw, _ := json.Marshal(got)
		if strings.Contains(string(raw), "temporary secret") {
			t.Fatal("temporary secret persisted")
		}
	}
	for _, suffix := range []string{"?charset=UTF8&charSet=GBK", "?sqlDialect=1&sql_dialect=3", "?user=a&user=b", "?password=secret", "?role=x&roleName=y", "?wireCrypt=disabled", "?mode=embedded", "?jvm_args=anything", "?driver_version=typed5", "?sqlDialect=2", "?connect_timeout_seconds=0", "?dataCharset=UTF8", "?ssl=true", "#fragment"} {
		if _, e := connections.ParseURI("firebird://u:p@localhost/alias" + suffix); e == nil {
			t.Fatal("ambiguous or unsupported options accepted", suffix)
		}
	}
	for _, uri := range []string{"firebird://localhost/", "firebird://localhost:0/alias", "firebird://localhost:65536/alias", "firebird://localhost/alias%3Fpassword=private", "jdbc:firebirdsql:embedded:/private/file"} {
		if _, e := connections.ParseURI(uri); e == nil {
			t.Fatal("invalid or unsupported target accepted")
		}
	}
}

func TestFirebirdProfilesRequireExplicitPinAtOpenAndRejectForeignSettings(t *testing.T) {
	p, _ := connections.Defaults(connections.Firebird)
	p.Name = "Firebird"
	p.Database = "server_alias"
	if _, e := connections.NormalizeProfile(p); e != nil {
		t.Fatal(e)
	}
	if _, e := connections.FirebirdProfileManagedConfig(p); e == nil {
		t.Fatal("unselected package admitted")
	}
	p.FirebirdOptions.DriverVersion = "typed5"
	p.FirebirdOptions.DriverSHA256 = strings.Repeat("a", 64)
	if _, e := connections.FirebirdProfileManagedConfig(p); e != nil {
		t.Fatal(e)
	}
	for _, mutate := range []func(*connections.Profile){
		func(p *connections.Profile) { p.Kind = connections.MySQL },
		func(p *connections.Profile) { p.TLSMode = "disable" },
		func(p *connections.Profile) { p.FirebirdOptions.DriverDirectory = "relative" },
		func(p *connections.Profile) { p.FirebirdOptions.MetadataReserve = p.FirebirdOptions.MaxConnections },
		func(p *connections.Profile) { p.FirebirdOptions.Version = 2 },
		func(p *connections.Profile) { p.Database = " alias " },
	} {
		bad := p
		mutate(&bad)
		if _, e := connections.NormalizeProfile(bad); e == nil {
			t.Fatal("foreign or ambiguous settings accepted")
		}
	}
}
