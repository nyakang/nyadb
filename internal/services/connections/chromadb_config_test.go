package connections_test

import (
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestChromaConfigPreservesNativeScopeAndRejectsForeignOptions(t *testing.T) {
	c, e := connections.NormalizeChromaConfig(connections.ChromaConfig{Endpoint: "http://127.0.0.1:8000/", Tenant: "tenant-中文", Database: "original-db", Auth: "token"})
	if e != nil || c.Endpoint != "http://127.0.0.1:8000" || c.Tenant != "tenant-中文" || c.Database != "original-db" {
		t.Fatal(c, e)
	}
	for _, endpoint := range []string{"ftp://localhost:8000", "http://user:password@localhost:8000", "http://localhost:0", "http://localhost:", "http://localhost/path", "http://localhost?secret=hidden", "http://localhost#fragment", "http://localhost/%2e%2e", "http://local host"} {
		if _, e = connections.NormalizeChromaConfig(connections.ChromaConfig{Endpoint: endpoint}); e == nil {
			t.Fatal("accepted unsupported target", endpoint)
		}
	}
	for _, secret := range []string{"", "two words", "line\nbreak", "中文"} {
		if connections.ValidateChromaCredential(c, secret) == nil {
			t.Fatal("invalid header credential accepted")
		}
	}
	if connections.ValidateChromaCredential(c, "original-token") != nil {
		t.Fatal("token rejected")
	}
	c.Auth = "none"
	if connections.ValidateChromaCredential(c, "original-token") == nil {
		t.Fatal("credential silently discarded")
	}
}

func TestChromaTLSConfigurationKeepsExplicitPolicy(t *testing.T) {
	c, e := connections.NormalizeChromaConfig(connections.ChromaConfig{Endpoint: "https://localhost:8000/"})
	if e != nil || c.TLSMode != "verify-full" {
		t.Fatal("HTTPS did not default to verification", e)
	}
	c.CAFile, c.ClientCertFile, c.ClientKeyFile, c.ServerName = "ca.pem", "client.pem", "client-key.pem", "original.local"
	if _, e = connections.NormalizeChromaConfig(c); e != nil {
		t.Fatal(e)
	}
	for _, mutate := range []func(*connections.ChromaConfig){func(c *connections.ChromaConfig) { c.TLSMode = "disable" }, func(c *connections.ChromaConfig) { c.TLSMode = "require" }, func(c *connections.ChromaConfig) { c.ClientKeyFile = "" }, func(c *connections.ChromaConfig) { c.ServerName = "name/path" }, func(c *connections.ChromaConfig) { c.Endpoint = "http://localhost:8000" }, func(c *connections.ChromaConfig) { c.TLSMode = "unknown" }} {
		bad := c
		mutate(&bad)
		if _, e = connections.NormalizeChromaConfig(bad); e == nil {
			t.Fatal("invalid TLS config accepted")
		}
	}
	c.TLSMode, c.CAFile, c.ServerName = "require", "", ""
	if _, e = connections.NormalizeChromaConfig(c); e != nil {
		t.Fatal("explicit encryption-only mode rejected", e)
	}
}
