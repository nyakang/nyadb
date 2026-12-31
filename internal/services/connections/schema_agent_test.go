package connections_test

import (
	"github.com/nyakang/nyadb/internal/services/connections"
	"strings"
	"testing"
)

func TestSchemaAgentURIAndPackageIsolation(t *testing.T) {
	for _, test := range []struct {
		prefix string
		kind   connections.Kind
		port   uint16
		user   string
	}{
		{"vastbase", connections.Vastbase, 5432, "vastbase"}, {"jdbc:vastbase", connections.Vastbase, 5432, "vastbase"},
		{"cache", connections.Cache, 1972, "_SYSTEM"}, {"jdbc:cache", connections.Cache, 1972, "_SYSTEM"},
		{"uxdb", connections.UXDB, 52025, "uxdb"}, {"jdbc:uxdb", connections.UXDB, 52025, "uxdb"},
		{"vertica", connections.Vertica, 5433, "dbadmin"}, {"jdbc:vertica", connections.Vertica, 5433, "dbadmin"},
		{"highgo", connections.HighGo, 5866, "highgo"}, {"jdbc:highgo", connections.HighGo, 5866, "highgo"},
		{"jdbc:gbase", connections.GBase8a, 5258, "gbasedbt"}, {"gbase8a", connections.GBase8a, 5258, "gbasedbt"}, {"jdbc:gbase8a", connections.GBase8a, 5258, "gbasedbt"},
		{"jdbc:gbasedbt-sqli", connections.GBase8s, 9088, "gbasedbt"}, {"gbase8s", connections.GBase8s, 9088, "gbasedbt"}, {"jdbc:gbase8s", connections.GBase8s, 9088, "gbasedbt"},
		{"gbase8c", connections.GBase8c, 5432, "gbase"}, {"jdbc:gbase8c", connections.GBase8c, 5432, "gbase"},
		{"oscar", connections.Oscar, 2003, "SYSDBA"}, {"jdbc:oscar", connections.Oscar, 2003, "SYSDBA"},
		{"xugu", connections.Xugu, 5138, ""}, {"jdbc:xugu", connections.Xugu, 5138, ""},
		{"yasdb", connections.YashanDB, 1688, "sys"}, {"jdbc:yasdb", connections.YashanDB, 1688, "sys"}, {"yashandb", connections.YashanDB, 1688, "sys"},
	} {
		defaults, err := connections.Defaults(test.kind)
		if err != nil || defaults.Port != test.port || defaults.Username != test.user {
			t.Error("defaults", test.kind)
		}
		prefix := test.prefix + "://"
		u, err := connections.ParseURI(prefix + "tester:a%40b@localhost/My_Db")
		p := u.Profile
		if err != nil || u.Password != "a@b" || p.Kind != test.kind || p.Port != test.port || p.Database != "My_Db" || p.Username != "tester" || p.SchemaAgentOptions.ConnectTimeoutSeconds != 30 {
			t.Fatal("uri", test.prefix, err)
		}
		for _, suffix := range []string{"host/", "host/db?user=bad", "host/db;host=bad", "host/db%2Fname", "host/db%20", "host,other/db", "host:0/db"} {
			if _, err := connections.ParseURI(prefix + "tester@" + suffix); err == nil {
				t.Error("accepted", suffix)
			}
		}
		p.SchemaAgentOptions.DriverVersion = "1.0"
		p.SchemaAgentOptions.DriverSHA256 = strings.Repeat("a", 64)
		if _, err := connections.NormalizeProfile(p); err != nil {
			t.Fatal(err)
		}
		for _, mutate := range []func(*connections.Profile){
			func(v *connections.Profile) { v.Kind = connections.Kylin },
			func(v *connections.Profile) { v.Username = " user" },
			func(v *connections.Profile) { v.Username = "user;IP=other" },
			func(v *connections.Profile) { v.SchemaAgentOptions.DriverSHA256 = "" },
			func(v *connections.Profile) { v.SchemaAgentOptions.DriverDirectory = "../driver" },
			func(v *connections.Profile) { v.SchemaAgentOptions.QueryTimeoutSeconds = 3601 },
			func(v *connections.Profile) { v.TLSMode = "require" },
		} {
			v := p
			mutate(&v)
			if _, err := connections.NormalizeProfile(v); err == nil {
				t.Error("invalid profile")
			}
		}
	}
	for _, secret := range []string{"a%3BIP=other", "%20secret", "secret%20", "a%0Ab", "a%0Db"} {
		if _, err := connections.ParseURI("xugu://tester:" + secret + "@localhost/Test"); err == nil {
			t.Error("invalid native credential")
		}
	}
}

func TestGBase8sServerURI(t *testing.T) {
	const base = "jdbc:gbasedbt-sqli://tester@localhost:9088/db:"
	u, err := connections.ParseURI(base + "GBASEDBTSERVER=gbase8s")
	if err != nil || u.Profile.Database != "db" || u.Profile.Kind != connections.GBase8s {
		t.Fatal(err)
	}
	for _, extra := range []string{"GBASEDBTSERVER=other", "GBASEDBTSERVER=gbase8s;DB_LOCALE=en_US", "USER=other", ""} {
		if _, err := connections.ParseURI(base + extra); err == nil {
			t.Error("accepted", extra)
		}
	}
}
