package connections_test

import (
	"github.com/nyakang/nyadb/internal/services/connections"
	"testing"
)

func TestMilvusTargetPreservesBasePathAndExplicitTLS(t *testing.T) {
	c, err := connections.NormalizeMilvusConfig(connections.MilvusConfig{Endpoint: "https://[::1]:19530/service/", Username: " root ", Database: " named "})
	if err != nil || c.Endpoint != "https://[::1]:19530/service" || c.Username != "root" || c.Database != "named" || c.TLSMode != "verify-full" {
		t.Fatalf("normalized target %+v %v", c, err)
	}
	for _, endpoint := range []string{"http://root:secret@localhost:19530", "http://localhost:19530/?secret=x", "http://localhost:19530/#x", "http://localhost:19530/a/../b", "http://localhost:19530/a/%2e%2e/b", "http://localhost:0", "http://localhost:70000", "http://localhost:19530//prefix"} {
		if _, err := connections.NormalizeMilvusConfig(connections.MilvusConfig{Endpoint: endpoint}); err == nil {
			t.Fatalf("ambiguous/credential-bearing target accepted: %s", endpoint)
		}
	}
	if _, err := connections.NormalizeMilvusConfig(connections.MilvusConfig{Endpoint: "http://localhost:19530", TLSMode: "require"}); err == nil {
		t.Fatal("TLS silently disabled")
	}
	if err := connections.ValidateMilvusCredential(c, "secret\r\nInjected: x"); err == nil {
		t.Fatal("header injection accepted")
	}
}
