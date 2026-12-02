package connections_test

import (
	"github.com/nyakang/nyadb/internal/services/connections"
	"testing"
)

func TestWeaviateNativeTargetRejectsEmbeddedSecretsAndUnsupportedTransport(t *testing.T) {
	for _, endpoint := range []string{"https://localhost:8080", "http://user:secret@localhost:8080", "http://localhost:0", "http://localhost:65536", "http://localhost:8080/path", "http://localhost:8080?token=secret", "http://localhost:8080#fragment"} {
		if _, e := connections.NormalizeWeaviateConfig(connections.WeaviateConfig{Endpoint: endpoint}); e == nil {
			t.Fatal(endpoint)
		}
	}
	c, e := connections.NormalizeWeaviateConfig(connections.WeaviateConfig{Endpoint: "http://[::1]:8080/", Auth: "token"})
	if e != nil || c.Endpoint != "http://[::1]:8080" {
		t.Fatal(c, e)
	}
	for _, secret := range []string{"", "bad\r\nheader", "token with space"} {
		if e := connections.ValidateWeaviateCredential(c, secret); e == nil {
			t.Fatal("invalid credential accepted")
		}
	}
	if e = connections.ValidateWeaviateCredential(c, "native-token"); e != nil {
		t.Fatal(e)
	}
}
