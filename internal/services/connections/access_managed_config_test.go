package connections_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestAccessManagedPathAndPin(t *testing.T) {
	dir := t.TempDir()
	c := connections.AccessManagedConfig{Path: filepath.Join(dir, "资料.MDB"), DriverVersion: "5.3.0", DriverSHA256: strings.Repeat("a", 64)}
	if got, err := connections.NormalizeAccessManagedConfig(c); err != nil || got.Path != c.Path || got.ConnectTimeoutSeconds != 30 {
		t.Fatal(got, err)
	}
	for _, path := range []string{"relative.mdb", filepath.Join(dir, "x;memory=false.accdb"), filepath.Join(dir, "x\n.accdb"), filepath.Join(dir, "x.db"), "jdbc:ucanaccess://x.accdb"} {
		bad := c
		bad.Path = path
		if _, err := connections.NormalizeAccessManagedConfig(bad); err == nil {
			t.Fatal("accepted", path)
		}
	}
	for _, mutate := range []func(*connections.AccessManagedConfig){
		func(c *connections.AccessManagedConfig) { c.DriverVersion = "../x" },
		func(c *connections.AccessManagedConfig) { c.DriverSHA256 = strings.Repeat("z", 64) },
		func(c *connections.AccessManagedConfig) { c.DriverSHA256 = "" },
		func(c *connections.AccessManagedConfig) { c.ConnectTimeoutSeconds = 301 },
		func(c *connections.AccessManagedConfig) { c.QueryTimeoutSeconds = -1 },
	} {
		bad := c
		mutate(&bad)
		if _, err := connections.NormalizeAccessManagedConfig(bad); err == nil {
			t.Fatal("invalid Access config accepted")
		}
	}
}
