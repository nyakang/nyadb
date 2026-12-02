package connections_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestWeaviatePublicURISeparatesTokenAndRejectsInventedNamespace(t *testing.T) {
	for _, raw := range []string{"weaviate://:original-token@localhost:8080", "weaviate://localhost?token=original-token"} {
		got, err := connections.ParseURI(raw)
		if err != nil || got.Profile.Kind != connections.Weaviate || got.Password != "original-token" || got.Profile.Database != "" || got.Profile.Username != "" {
			t.Fatal("connection-scoped URI lost native settings", err)
		}
		cfg, err := connections.WeaviateProfileConfig(got.Profile)
		if err != nil || cfg.Endpoint != "http://localhost:8080" || cfg.Auth != "token" {
			t.Fatal("native transport changed", cfg, err)
		}
		raw, _ := json.Marshal(got.Profile)
		if strings.Contains(string(raw), got.Password) {
			t.Fatal("credential persisted in profile")
		}
	}
	for _, raw := range []string{"weaviate://localhost?auth=token", "weaviate://[::1]:8081?sslmode=verify-full&server_name=native.local", "weaviate://localhost?sslmode=require"} {
		if _, err := connections.ParseURI(raw); err != nil {
			t.Fatal("explicit native policy rejected", err)
		}
	}
	for _, raw := range []string{
		"weaviate://user:token@localhost", "weaviate://localhost/database", "weaviate://localhost?tenant=original",
		"weaviate://localhost?database=original", "weaviate://localhost?auth=basic", "weaviate://localhost?token=secret&auth=none",
		"weaviate://:secret@localhost?token=second", "weaviate://localhost?auth=token&auth=none", "weaviate://localhost?connect_timeout=0",
		"weaviate://localhost?request_timeout=601", "weaviate://localhost?ca_file=ca.pem", "weaviate://localhost?sslmode=require&server_name=other",
		"weaviate://localhost?sslmode=verify-full&client_cert_file=cert.pem", "weaviate://localhost#token", "weaviate://localhost?unknown=1",
	} {
		if _, err := connections.ParseURI(raw); err == nil {
			t.Fatal("ambiguous or unsupported URI accepted")
		}
	}
}

func TestWeaviatePublicProfileRejectsForeignOptionsAndAuthDowngrade(t *testing.T) {
	p, err := connections.Defaults(connections.Weaviate)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "native"
	for _, mutate := range []func(*connections.Profile){
		func(p *connections.Profile) { p.WeaviateOptions.Auth = "" },
		func(p *connections.Profile) { p.WeaviateOptions.RequestTimeoutSeconds = 0 },
		func(p *connections.Profile) { p.Kind = connections.PostgreSQL },
		func(p *connections.Profile) { p.MySQLAdvanced.Charset = "utf8mb4" },
		func(p *connections.Profile) { p.Host = "localhost/path" },
		func(p *connections.Profile) { p.Username = " " },
		func(p *connections.Profile) { p.Database = "Weaviate" },
	} {
		bad := p
		mutate(&bad)
		if _, err := connections.NormalizeProfile(bad); err == nil {
			t.Fatal("foreign or unaccepted profile options accepted")
		}
	}
	d, ok := connections.Describe(connections.Weaviate)
	if !ok || d.Dialect != "weaviate" || !d.Capabilities.Documents || d.Capabilities.EditableTables || d.Capabilities.Import {
		t.Fatal("unsupported capabilities exposed")
	}
}
