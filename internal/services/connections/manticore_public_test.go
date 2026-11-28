package connections_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestManticorePublicIndependentNativeProfileAndCredentials(t *testing.T) {
	p, err := connections.Defaults(connections.ManticoreSearch)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "native original"
	p.Username = " original user "
	checked, err := connections.NormalizeProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := connections.ManticoreProfileConfig(checked)
	if err != nil {
		t.Fatal(err)
	}
	d, ok := connections.Describe(p.Kind)
	if !ok || p.Kind.IsMySQLFamily() || d.ClientFamily != "manticore" || cfg.Port != 9306 || cfg.Username != p.Username || checked.Database != "Manticore" {
		t.Fatal("native identity changed", checked, d, cfg)
	}
	if d.Capabilities.Transactions || d.Capabilities.Accounts || d.Capabilities.Explain || d.Capabilities.Import || !d.Capabilities.Query || !d.Capabilities.EditableTables || !d.Capabilities.DesignTables {
		t.Fatal("native feature boundary", d.Capabilities)
	}
	parsed, err := connections.ParseURI("manticoresearch://%20original%20user%20:original-secret@[::1]:9306/Manticore?connect_timeout=11&query_timeout=61&max_connections=2&sql_max_connections=3")
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Profile.Kind != p.Kind || parsed.Profile.Username != p.Username || parsed.Password != "original-secret" || parsed.Profile.ManticoreOptions.SQLMaxConnections != 3 {
		t.Fatal("URI lost original fields")
	}
	raw, err := json.Marshal(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "original-secret") {
		t.Fatal("secret entered public JSON")
	}
}
func TestManticorePublicRejectsForeignOrUnsupportedSettings(t *testing.T) {
	p, _ := connections.Defaults(connections.ManticoreSearch)
	p.Name = "original"
	for name, edit := range map[string]func(*connections.Profile){
		"mysql":        func(p *connections.Profile) { p.MySQLAdvanced = connections.DefaultMySQLAdvanced() },
		"catalog":      func(p *connections.Profile) { p.Database = "information_schema" },
		"tls":          func(p *connections.Profile) { p.TLSMode = "require" },
		"future":       func(p *connections.Profile) { p.ManticoreOptions.Version = 2 },
		"zero timeout": func(p *connections.Profile) { p.ManticoreOptions.ConnectTimeoutSeconds = 0 },
		"zero port":    func(p *connections.Profile) { p.Port = 0 },
		"foreign kind": func(p *connections.Profile) { p.Kind = connections.MySQL },
	} {
		t.Run(name, func(t *testing.T) {
			copy := p
			edit(&copy)
			if _, err := connections.NormalizeProfile(copy); !errors.Is(err, connections.ErrInvalid) {
				t.Fatal("invalid settings accepted", err)
			}
		})
	}
	for _, uri := range []string{
		"manticoresearch://localhost/information_schema",
		"manticoresearch://localhost:0",
		"manticoresearch://localhost:",
		"manticoresearch://localhost?connect_timeout=10&connect_timeout=20",
		"manticoresearch://localhost?Connect_timeout=10",
		"manticoresearch://localhost?sslmode=require",
		"manticoresearch://localhost?password=secret",
		"manticoresearch://localhost?initial_sql=SELECT+1",
		"manticoresearch://localhost?ssh_agent_socket=/tmp/a",
		"manticoresearch://localhost?sql_max_connections=33",
		"manticoresearch://localhost#fragment",
	} {
		if _, err := connections.ParseURI(uri); err == nil {
			t.Error("unsupported URI accepted", uri)
		}
	}
}
