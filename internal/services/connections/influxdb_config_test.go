package connections_test

import (
	"github.com/nyakang/nyadb/internal/services/connections"
	"testing"
)

func TestInfluxDBVersionsAuthenticationAndNamespaceSeparation(t *testing.T) {
	valid := connections.InfluxDBConfig{Version: 2, Endpoint: "https://localhost:8086", Auth: "token", Organization: "native org", Database: "bucket", APIPath: "/owned/influx/", URLParams: "epoch=ns"}
	normalized, err := connections.NormalizeInfluxDBConfig(valid)
	if err != nil || normalized.APIPath != "/owned/influx" || normalized.Database != "bucket" || normalized.TLSMode != "verify-full" {
		t.Fatal("native config", err)
	}
	if connections.ValidateInfluxDBCredential(normalized, "token152") != nil {
		t.Fatal("token rejected")
	}
	invalid := []func(*connections.InfluxDBConfig){func(c *connections.InfluxDBConfig) { c.Version = 3 }, func(c *connections.InfluxDBConfig) { c.Organization = "" }, func(c *connections.InfluxDBConfig) { c.Auth = "basic" }, func(c *connections.InfluxDBConfig) { c.Username = "ignored" }, func(c *connections.InfluxDBConfig) { c.Endpoint = "https://user:password@localhost" }, func(c *connections.InfluxDBConfig) { c.APIPath = "/a/../b" }, func(c *connections.InfluxDBConfig) { c.URLParams = "u=leaked" }, func(c *connections.InfluxDBConfig) { c.URLParams = "org=other" }, func(c *connections.InfluxDBConfig) { c.URLParams = "limit=1" }, func(c *connections.InfluxDBConfig) { c.URLParams = "epoch=ns&epoch=s" }, func(c *connections.InfluxDBConfig) { c.TLSMode = "disable" }, func(c *connections.InfluxDBConfig) { c.RequestTimeoutSeconds = -1 }}
	for i, modify := range invalid {
		c := valid
		modify(&c)
		if _, err := connections.NormalizeInfluxDBConfig(c); err == nil {
			t.Fatal("invalid accepted", i)
		}
	}
	v1 := connections.InfluxDBConfig{Version: 1, Endpoint: "http://localhost:8086", Auth: "basic", Username: "native"}
	if _, err := connections.NormalizeInfluxDBConfig(v1); err != nil {
		t.Fatal(err)
	}
	v1.Username = "native:wrong"
	if _, err := connections.NormalizeInfluxDBConfig(v1); err == nil {
		t.Fatal("invalid basic user")
	}
}
