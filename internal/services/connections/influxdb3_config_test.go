package connections_test

import (
	"github.com/nyakang/nyadb/internal/services/connections"
	"testing"
)

func TestInfluxDB3OriginalRouteAndCredentialPolicy(t *testing.T) {
	original := connections.InfluxDB3Config{Endpoint: "https://127.0.0.1:8181/", Auth: "token", Database: "metrics", APIPath: "/owned/influx/", URLParams: "trace=1", ServerName: "influx.native"}
	cfg, e := connections.NormalizeInfluxDB3Config(original)
	if e != nil || cfg.Endpoint != "https://127.0.0.1:8181" || cfg.APIPath != "/owned/influx" || cfg.TLSMode != "verify-full" || cfg.Database != "metrics" {
		t.Fatal(cfg, e)
	}
	if e = connections.ValidateInfluxDB3Credential(cfg, "apiv3_original-token"); e != nil {
		t.Fatal(e)
	}
	for _, secret := range []string{"", "two tokens", "token\n", "中文"} {
		if connections.ValidateInfluxDB3Credential(cfg, secret) == nil {
			t.Fatal("invalid bearer accepted")
		}
	}
	for _, mutate := range []func(*connections.InfluxDB3Config){
		func(c *connections.InfluxDB3Config) { c.Endpoint = "https://user:secret@host:8181" },
		func(c *connections.InfluxDB3Config) { c.Endpoint = "https://host:8181/proxy" },
		func(c *connections.InfluxDB3Config) { c.Endpoint = "https://host:0" },
		func(c *connections.InfluxDB3Config) { c.TLSMode = "disable" },
		func(c *connections.InfluxDB3Config) { c.TLSMode = "require" },
		func(c *connections.InfluxDB3Config) { c.APIPath = "/../other" },
		func(c *connections.InfluxDB3Config) { c.APIPath = "//other" },
		func(c *connections.InfluxDB3Config) { c.APIPath = "/own%2fed" },
		func(c *connections.InfluxDB3Config) { c.URLParams = "db=other" },
		func(c *connections.InfluxDB3Config) { c.URLParams = "format=csv" },
		func(c *connections.InfluxDB3Config) { c.URLParams = "trace=1&trace=2" },
		func(c *connections.InfluxDB3Config) { c.URLParams = "Token=secret" },
		func(c *connections.InfluxDB3Config) { c.URLParams = "trace=%0a" },
	} {
		bad := original
		mutate(&bad)
		if _, e := connections.NormalizeInfluxDB3Config(bad); e == nil {
			t.Fatal("invalid policy accepted", bad)
		}
	}
	anonymous, e := connections.NormalizeInfluxDB3Config(connections.InfluxDB3Config{Endpoint: "http://localhost:8181"})
	if e != nil || connections.ValidateInfluxDB3Credential(anonymous, "unexpected") == nil {
		t.Fatal("implicit token fallback")
	}
}
