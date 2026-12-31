package connections_test

import (
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestIRISManagedTargetAndDriverPin(t *testing.T) {
	type config = connections.IRISManagedConfig
	c := config{Host: "127.0.0.1", Database: "user", Username: "_SYSTEM", DriverVersion: "3.11.1", DriverSHA256: strings.Repeat("a", 64)}
	got, err := connections.NormalizeIRISManagedConfig(c)
	if err != nil || got.Port != 1972 || got.Database != "USER" || got.ConnectTimeoutSeconds != 30 {
		t.Fatal(got, err)
	}
	for _, change := range []func(*config){
		func(v *config) { v.Host = "db:50001" },
		func(v *config) { v.Host = "db/other" },
		func(v *config) { v.Host = "a;user=other" },
		func(v *config) { v.Port = 65536 },
		func(v *config) { v.Database = "DB:sslConnection=false;" },
		func(v *config) { v.Database = "db?password=secret" },
		func(v *config) { v.Username = "" },
		func(v *config) { v.DriverSHA256 = strings.Repeat("z", 64) },
		func(v *config) { v.DriverVersion = "../iris" },
		func(v *config) { v.QueryTimeoutSeconds = -1 },
	} {
		v := c
		change(&v)
		if _, err := connections.NormalizeIRISManagedConfig(v); err == nil {
			t.Fatal("invalid target or package accepted")
		}
	}
}

func TestIRISURIDraftCannotOverrideDriverOrTransport(t *testing.T) {
	for _, prefix := range []string{"iris://", "jdbc:iris://"} {
		imported, err := connections.ParseURI(prefix + "operator:a%40b@[::1]:50001/user")
		p := imported.Profile
		if err != nil || p.Kind != connections.IRIS || p.Host != "::1" || p.Port != 50001 || p.Username != "operator" || p.Database != "USER" || imported.Password != "a@b" {
			t.Fatal("IRIS URI", err)
		}
		if _, err = connections.IRISProfileManagedConfig(p); err == nil {
			t.Fatal("unselected driver accepted at open")
		}
		p.IRISOptions.DriverVersion = "3.11.1"
		p.IRISOptions.DriverSHA256 = strings.Repeat("b", 64)
		if _, err = connections.IRISProfileManagedConfig(p); err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"host/DB?sslConnection=true", "host/DB:sslConnection=true;", "host/DB?driver_directory=/tmp", "host/DB/extra", "host:/DB", "host:0/DB", "host/%00DB", "host/DB#fragment", "host/", "host/bad:namespace", "admin:%00@host/DB"} {
			if _, err := connections.ParseURI(prefix + bad); err == nil {
				t.Fatal("invalid URI accepted")
			}
		}
		for _, change := range []func(*connections.Profile){
			func(v *connections.Profile) { v.TLSMode = "require" },
			func(v *connections.Profile) { v.Kind = connections.Firebird },
			func(v *connections.Profile) { v.IRISOptions.DriverDirectory = "../relative" },
			func(v *connections.Profile) { v.IRISOptions.ConnectTimeoutSeconds = 0 },
			func(v *connections.Profile) { v.IRISOptions.QueryTimeoutSeconds = 3601 },
			func(v *connections.Profile) { v.IRISOptions.Version = 2 },
		} {
			v := p
			change(&v)
			if _, err := connections.NormalizeProfile(v); err == nil {
				t.Fatal("unsafe profile accepted")
			}
		}
	}
}
