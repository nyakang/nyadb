package connections_test

import (
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestFirebirdInternalConfigKeepsOriginalDatabaseAndRejectsURLOverrides(t *testing.T) {
	base := connections.FirebirdManagedConfig{Host: "::1", Database: "/srv/data/Quoted Name.fdb", Username: "SYSDBA", DriverVersion: "jaybird-6.0.7", DriverSHA256: strings.Repeat("a", 64)}
	c, err := connections.NormalizeFirebirdManagedConfig(base)
	if err != nil || c.Database != base.Database || c.Port != 3050 || c.Charset != "UTF8" || c.SQLDialect != 3 {
		t.Fatal(c, err)
	}
	for _, mutate := range []func(*connections.FirebirdManagedConfig){
		func(c *connections.FirebirdManagedConfig) { c.Host = "user@localhost" },
		func(c *connections.FirebirdManagedConfig) { c.Database = "db?password=secret" },
		func(c *connections.FirebirdManagedConfig) { c.Charset = "UTF8&password=secret" },
		func(c *connections.FirebirdManagedConfig) { c.DataCharset = "unverified" },
		func(c *connections.FirebirdManagedConfig) { c.DriverSHA256 = strings.Repeat("A", 64) },
		func(c *connections.FirebirdManagedConfig) { c.MetadataReserve = c.MaxConnections + 10 },
	} {
		v := base
		mutate(&v)
		if _, err := connections.NormalizeFirebirdManagedConfig(v); err == nil {
			t.Fatal("invalid config admitted")
		}
	}
}
