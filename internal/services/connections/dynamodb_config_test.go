package connections_test

import (
	"github.com/nyakang/nyadb/internal/services/connections"
	"strings"
	"testing"
)

func TestDynamoDBExplicitTargetAndCredentials(t *testing.T) {
	original := connections.DynamoDBConfig{Endpoint: "https://dynamodb.us-east-1.amazonaws.com/", AccessKeyID: "AKIAEXPLICITFIXTURE"}
	cfg, e := connections.NormalizeDynamoDBConfig(original)
	if e != nil || cfg.Region != "us-east-1" || cfg.TLSMode != "verify-full" || strings.HasSuffix(cfg.Endpoint, "/") {
		t.Fatal("explicit signing target", e)
	}
	for _, endpoint := range []string{"", "https://user:secret@example.test", "https://example.test/?region=other", "https://example.test/#", "https://example.test/?", "https://example.test/path", "https://example.test:0", "https://example.test:65536", "https://example.test:", "http://example.test/../", "http://example.test/\\host"} {
		c := original
		c.Endpoint = endpoint
		if _, e = connections.NormalizeDynamoDBConfig(c); e == nil {
			t.Errorf("unsafe target admitted: %q", endpoint)
		}
	}
	for _, edit := range []func(*connections.DynamoDBConfig){func(c *connections.DynamoDBConfig) { c.Region = "us-east-1/other" }, func(c *connections.DynamoDBConfig) { c.AccessKeyID = "" }, func(c *connections.DynamoDBConfig) { c.AccessKeyID = "key\nheader" }, func(c *connections.DynamoDBConfig) { c.TLSMode = "disable" }, func(c *connections.DynamoDBConfig) { c.TLSMode = "require" }, func(c *connections.DynamoDBConfig) { c.Endpoint = "http://localhost:8000"; c.CAFile = "ca.pem" }, func(c *connections.DynamoDBConfig) { c.RequestTimeoutSeconds = 601 }} {
		c := original
		edit(&c)
		if _, e = connections.NormalizeDynamoDBConfig(c); e == nil {
			t.Fatal("invalid explicit policy accepted")
		}
	}
	for _, secrets := range [][2]string{{"", ""}, {"secret\nheader", ""}, {"secret", "token\rheader"}, {strings.Repeat("s", 4097), ""}, {"secret", strings.Repeat("t", 16385)}} {
		if connections.ValidateDynamoDBSecrets(secrets[0], secrets[1]) == nil {
			t.Fatal("invalid secret admitted")
		}
	}
	if connections.ValidateDynamoDBSecrets("explicitSecret+/=", "temporaryToken+/=") != nil {
		t.Fatal("valid explicit secret rejected")
	}
}
