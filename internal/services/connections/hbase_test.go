package connections_test

import (
	"errors"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestHBaseNativeProfileAndURIIdentity(t *testing.T) {
	u, err := connections.ParseURI("hbase://user:original%3Asecret@[::1]:8081?query_timeout=120&connect_timeout=7&read_only=true")
	if err != nil || u.Password != "original:secret" || u.Profile.Kind != connections.HBase || u.Profile.Host != "::1" || u.Profile.Port != 8081 || !u.Profile.HBaseOptions.ReadOnly || u.Profile.HBaseOptions.QueryTimeoutSeconds != 120 || u.Profile.HBaseOptions.ConnectTimeoutSeconds != 7 {
		t.Fatalf("native HBase profile changed: %v %+v", err, u.Profile)
	}
	d, _ := connections.Describe(connections.HBase)
	if d.DefaultPort != 8080 || d.Capabilities.Query || !d.Capabilities.Metadata || !d.Capabilities.Objects || !d.Capabilities.EditableTables {
		t.Fatal("HBase REST semantics changed unexpectedly")
	}
	for _, raw := range []string{"hbase://host/namespace", "hbase://host:0", "hbase://host?password=secret", "hbase://host?schema=public", "hbase://host?query_timeout=0", "hbase://host?query_timeout=1&query_timeout=2", "hbase://host?read_only=1", "hbase://host#fragment"} {
		if _, e := connections.ParseURI(raw); e == nil {
			t.Fatal("ambiguous or unsupported HBase URI admitted", raw)
		}
	}
	p, _ := connections.Defaults(connections.PostgreSQL)
	p.Name = "other"
	p.HBaseOptions = u.Profile.HBaseOptions
	if _, err = connections.NormalizeProfile(p); !errors.Is(err, connections.ErrInvalid) {
		t.Fatal("foreign HBase options admitted", err)
	}
}
