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
