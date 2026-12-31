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
