package connections_test

import (
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestKylinProjectAndDriver(t *testing.T) {
	for _, prefix := range []string{"kylin://", "jdbc:kylin://"} {
		u, err := connections.ParseURI(prefix + "localhost/learn_Kylin")
		p := u.Profile
		if err != nil || p.Kind != connections.Kylin || p.Username != "ADMIN" || p.Port != 7070 || p.Database != "learn_Kylin" || p.KylinOptions.ConnectTimeoutSeconds != 30 {
			t.Fatal("defaults", err)
		}
		u, err = connections.ParseURI(prefix + "analyst:a%40b@localhost:10001/nyadb")
		if err != nil || u.Password != "a@b" || u.Profile.Username != "analyst" || u.Profile.Port != 10001 {
			t.Fatal("credentials", err)
		}
		for _, bad := range []string{"host", "host:0/p", "host:/p", "host/p/schema", "host/p?ssl=true", "host/p;user=other", "host/p%2Fz", "host/p%20", "host/p#fragment", "host/..", "host/p?driver_directory=/tmp", "a%3Ab@host/p", "abc,other/p"} {
			if _, err = connections.ParseURI(prefix + bad); err == nil {
				t.Error("accepted", bad)
			}
		}
		p.KylinOptions.DriverVersion = "5.0.5"
		p.KylinOptions.DriverSHA256 = strings.Repeat("e", 64)
		if _, err = connections.NormalizeProfile(p); err != nil {
			t.Fatal(err)
		}
		for _, change := range []func(*connections.Profile){
			func(v *connections.Profile) { v.Kind = connections.IRIS },
			func(v *connections.Profile) { v.KylinOptions.Version = 2 },
			func(v *connections.Profile) { v.KylinOptions.DriverSHA256 = "" },
			func(v *connections.Profile) { v.KylinOptions.DriverDirectory = "../dir" },
			func(v *connections.Profile) { v.KylinOptions.QueryTimeoutSeconds = 3601 },
			func(v *connections.Profile) { v.Username = "" },
			func(v *connections.Profile) { v.TLSMode = "require" },
		} {
			v := p
			change(&v)
			if _, err = connections.NormalizeProfile(v); err == nil {
				t.Fatal("accepted invalid profile")
			}
		}
	}
}
