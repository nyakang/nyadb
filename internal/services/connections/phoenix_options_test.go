package connections_test

import (
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestPhoenixManagedURLs(t *testing.T) {
	for _, tc := range []struct {
		url, mode string
		port      uint16
	}{
		{"jdbc:phoenix:localhost", connections.PhoenixDirect, 2181},
		{"jdbc:phoenix:server:2182:/hbase", connections.PhoenixDirect, 2182},
		{"jdbc:phoenix:thin:url=http://localhost:8765;serialization=PROTOBUF", connections.PhoenixQueryServer, 8765},
	} {
		draft, err := connections.ParseURI(tc.url)
		if err != nil || draft.Profile.Kind != connections.Phoenix || draft.Profile.PhoenixOptions.Mode != tc.mode || draft.Profile.Port != tc.port || draft.Password != "" {
			t.Fatal("URI", tc.url, err)
		}
	}
	for _, url := range []string{"jdbc:phoenix:host:2181:/other", "jdbc:phoenix:host;hbase.foo=x", "jdbc:phoenix:host,other", "jdbc:phoenix:host:0", "jdbc:phoenix:thin:url=http://user@host:8765;serialization=PROTOBUF", "jdbc:phoenix:thin:url=https://host:8765;serialization=PROTOBUF", "jdbc:phoenix:thin:url=http://host;serialization=JSON", "jdbc:phoenix:thin:url=http://host;password=redacted;serialization=PROTOBUF"} {
		if _, err := connections.ParseURI(url); err == nil || strings.Contains(err.Error(), "redacted") {
			t.Fatal("unsafe Phoenix import")
		}
	}
	p, _ := connections.Defaults(connections.Phoenix)
	p.Name = "Phoenix"
	for _, mutate := range []func(*connections.Profile){
		func(v *connections.Profile) { v.Username = "example" },
		func(v *connections.Profile) { v.PhoenixOptions.DriverDirectory = "relative" },
		func(v *connections.Profile) { v.PhoenixOptions.DriverVersion = "v1" },
		func(v *connections.Profile) { v.PhoenixOptions.Mode = "custom" },
		func(v *connections.Profile) { v.PhoenixOptions.QueryTimeoutSeconds = -1 },
		func(v *connections.Profile) { v.Kind = connections.MySQL },
		func(v *connections.Profile) { v.TLSMode = "require" },
	} {
		v := p
		mutate(&v)
		if _, err := connections.NormalizeProfile(v); err == nil {
			t.Fatal("unsupported profile accepted")
		}
	}
}
