package connections_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestChromaPublicURIKeepsScopeCredentialAndExplicitTransport(t *testing.T) {
	for _, raw := range []string{
		"chromadb://tenant-original:original-token@localhost:8000/database-original",
		"chromadb://localhost/database-original?tenant=tenant-original&token=original-token",
	} {
		got, err := connections.ParseURI(raw)
		if err != nil || got.Profile.Kind != connections.ChromaDB || got.Profile.Username != "tenant-original" || got.Profile.Database != "database-original" || got.Password != "original-token" {
			t.Fatal("native URI lost identity or credential", err)
		}
		public, _ := json.Marshal(got.Profile)
		if strings.Contains(string(public), got.Password) {
			t.Fatal("credential persisted in profile")
		}
		cfg, err := connections.ChromaProfileConfig(got.Profile)
		if err != nil || cfg.Endpoint != "http://localhost:8000" || cfg.Auth != "token" {
			t.Fatal(cfg, err)
		}
	}
	for _, raw := range []string{"chromadb://localhost?auth=token", "chromadb://localhost?sslmode=require", "chromadb://[::1]:8001?sslmode=verify-full&server_name=native.local"} {
		if _, err := connections.ParseURI(raw); err != nil {
			t.Fatal("explicit session credential/transport rejected", err)
		}
	}
	for _, raw := range []string{
		"chromadb://localhost?auth=basic", "chromadb://localhost?token=secret&auth=none", "chromadb://tenant:secret@localhost?token=second",
		"chromadb://tenant@localhost?tenant=other", "chromadb://localhost/original?database=other", "chromadb://localhost/a/b",
		"chromadb://localhost/%2f", "chromadb://localhost?auth=token&auth=none", "chromadb://localhost?connect_timeout=0",
		"chromadb://localhost?request_timeout=601", "chromadb://localhost?ca_file=ca.pem", "chromadb://localhost?sslmode=require&server_name=other",
		"chromadb://localhost?sslmode=verify-full&client_cert_file=cert.pem", "chromadb://localhost#token", "chromadb://localhost?unknown=1",
	} {
		if _, err := connections.ParseURI(raw); err == nil {
			t.Fatal("invalid or ambiguous native URI accepted")
		}
	}
}

func TestChromaPublicProfileRejectsForeignOptionsAndAuthDowngrade(t *testing.T) {
	p, _ := connections.Defaults(connections.ChromaDB)
	p.Name, p.Username, p.Database = "native", " tenant ", " database "
	got, err := connections.NormalizeProfile(p)
	if err != nil || got.Username != p.Username || got.Database != p.Database {
		t.Fatal("native scope trimmed", err)
	}
	for _, mutate := range []func(*connections.Profile){
		func(p *connections.Profile) { p.ChromaOptions.Auth = "" },
		func(p *connections.Profile) { p.ChromaOptions.RequestTimeoutSeconds = 0 },
		func(p *connections.Profile) { p.Kind = connections.PostgreSQL },
		func(p *connections.Profile) { p.MySQLAdvanced.Charset = "utf8mb4" },
		func(p *connections.Profile) { p.Host = "localhost/path" },
	} {
		bad := p
		mutate(&bad)
		if _, err := connections.NormalizeProfile(bad); err == nil {
			t.Fatal("invalid/foreign native options accepted")
		}
	}
	d, ok := connections.Describe(connections.ChromaDB)
	if !ok || d.Dialect != "chromadb" || !d.Capabilities.Documents || d.Capabilities.EditableTables || d.Capabilities.Import {
		t.Fatal("unsupported product capability exposed")
	}
}
