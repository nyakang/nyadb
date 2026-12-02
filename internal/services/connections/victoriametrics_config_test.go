package connections_test

import (
	"github.com/nyakang/nyadb/internal/services/connections"
	"testing"
)

func TestVictoriaMetricsConfigBindsOriginalPrefixAndAuth(t *testing.T) {
	for _, path := range []string{"/", "/prometheus", "/select/42/prometheus", "/proxy/prometheus/", "/select/42:7/prometheus", "/proxy/select/42:0/prometheus"} {
		cfg, e := connections.NormalizeVictoriaMetricsConfig(connections.VictoriaMetricsConfig{Endpoint: "https://localhost:8428", APIPath: path, Auth: "basic", Username: "fixture"})
		if e != nil {
			t.Fatal(e)
		}
		again, e := connections.NormalizeVictoriaMetricsConfig(cfg)
		if e != nil || again != cfg {
			t.Fatal("normalization changed original scope", e)
		}
	}
	for _, cfg := range []connections.VictoriaMetricsConfig{{Endpoint: "http://user:secret@host"}, {Endpoint: "http://host/path"}, {Endpoint: "http://host?x=1"}, {Endpoint: "http://host", APIPath: "/select/../prometheus"}, {Endpoint: "http://host", APIPath: "/select/%34%32/prometheus"}, {Endpoint: "http://host", APIPath: "//prometheus"}, {Endpoint: "http://host", APIPath: "/select/42:4294967296/prometheus"}, {Endpoint: "http://host", APIPath: "/select/42:07/prometheus"}, {Endpoint: "http://host", APIPath: "/arbitrary/a:b/path"}, {Endpoint: "http://host", Auth: "basic"}, {Endpoint: "http://host", Username: "fixture"}, {Endpoint: "http://host", Auth: "basic", Username: "a:b"}, {Endpoint: "http://host", Lookback: "0h"}, {Endpoint: "https://host", TLSMode: "require", CAFile: "ca.pem"}} {
		if _, e := connections.NormalizeVictoriaMetricsConfig(cfg); e == nil {
			t.Fatal("ambiguous configuration accepted")
		}
	}
}
