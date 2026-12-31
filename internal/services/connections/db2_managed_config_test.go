package connections_test

import (
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestDB2ManagedTargetAndDriverPin(t *testing.T) {
	type config = connections.DB2ManagedConfig
	c := config{Host: "127.0.0.1", Database: "nyadbit", Username: "db2inst1", DriverVersion: "11.5.9.0", DriverSHA256: strings.Repeat("a", 64)}
	got, err := connections.NormalizeDB2ManagedConfig(c)
	if err != nil || got.Port != 50000 || got.Database != "NYADBIT" || got.ConnectTimeoutSeconds != 30 {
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
		func(v *config) { v.DriverVersion = "../db2" },
		func(v *config) { v.QueryTimeoutSeconds = -1 },
	} {
		v := c
		change(&v)
		if _, err := connections.NormalizeDB2ManagedConfig(v); err == nil {
			t.Fatal("invalid target or package accepted")
		}
	}
}

func TestDB2URIDraftCannotOverrideDriverOrTransport(t *testing.T) {
	for _, prefix := range []string{"db2://", "jdbc:db2://"} {
		imported, err := connections.ParseURI(prefix + "operator:a%40b@[::1]:50001/nyadbit")
		p := imported.Profile
		if err != nil || p.Kind != connections.DB2 || p.Host != "::1" || p.Port != 50001 || p.Username != "operator" || p.Database != "NYADBIT" || imported.Password != "a@b" {
			t.Fatal("Db2 URI", err)
		}
		if _, err = connections.DB2ProfileManagedConfig(p); err == nil {
			t.Fatal("unselected driver accepted at open")
		}
		p.DB2Options.DriverVersion = "11.5.9.0"
		p.DB2Options.DriverSHA256 = strings.Repeat("b", 64)
		if _, err = connections.DB2ProfileManagedConfig(p); err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"host/DB?sslConnection=true", "host/DB:sslConnection=true;", "host/DB?driver_directory=/tmp", "host/DB/extra", "host:/DB", "host:0/DB", "host/%00DB", "host/DB#fragment", "host/", "host/dbnamewaytoolong", "admin:%00@host/DB"} {
			if _, err := connections.ParseURI(prefix + bad); err == nil {
				t.Fatal("invalid URI accepted")
			}
		}
		for _, change := range []func(*connections.Profile){
			func(v *connections.Profile) { v.TLSMode = "require" },
			func(v *connections.Profile) { v.Kind = connections.Firebird },
			func(v *connections.Profile) { v.DB2Options.DriverDirectory = "../relative" },
			func(v *connections.Profile) { v.DB2Options.ConnectTimeoutSeconds = 0 },
			func(v *connections.Profile) { v.DB2Options.QueryTimeoutSeconds = 3601 },
			func(v *connections.Profile) { v.DB2Options.Version = 2 },
		} {
			v := p
			change(&v)
			if _, err := connections.NormalizeProfile(v); err == nil {
				t.Fatal("unsafe profile accepted")
			}
		}
	}
}
