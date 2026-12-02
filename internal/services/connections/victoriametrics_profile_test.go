package connections_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestVictoriaMetricsURIOriginalRouteWindowAndSeparateSecret(t *testing.T) {
	for _, tc := range []struct{ raw, endpoint, path, window, username, secret, tls string }{
		{"http://vm_user:secret@vm.example.com:8428/prometheus", "http://vm.example.com:8428", "/prometheus", "1h", "vm_user", "secret", "disable"},
		{"https://vm.example.com/select/42/prometheus?lookback=7d", "https://vm.example.com:8428", "/select/42/prometheus", "7d", "", "", "verify-full"},
		{"victoriametricss://fixture:p%40ss%3Aword@[::1]:8481/owned/select/42:7/prometheus?lookback=30m", "https://[::1]:8481", "/owned/select/42:7/prometheus", "30m", "fixture", "p@ss:word", "verify-full"},
		{"victoriametrics://fixture@localhost/?sslmode=require", "https://localhost:8428", "/", "1h", "fixture", "", "require"},
	} {
		got, err := connections.ParseVictoriaMetricsURI(tc.raw)
		if err != nil {
			t.Fatal("native URI rejected", err)
		}
		cfg, err := connections.VictoriaMetricsProfileConfig(got.Profile)
		if err != nil || cfg.Endpoint != tc.endpoint || cfg.APIPath != tc.path || cfg.Lookback != tc.window || cfg.Username != tc.username || got.Password != tc.secret || cfg.TLSMode != tc.tls || got.Profile.Database != "" {
			t.Fatal("native URI changed", err)
		}
		if tc.secret != "" {
			raw, err := json.Marshal(got)
			if err != nil || strings.Contains(string(raw), tc.secret) || strings.Contains(fmt.Sprintf("%#v", got), tc.secret) {
				t.Fatal("URI credential leaked")
			}
		}
	}
	for _, raw := range []string{
		"https://localhost?sslmode=disable", "victoriametricss://localhost?sslmode=disable", "http://localhost?sslmode=verify-full",
		"http://fixture:secret@localhost?auth=none", "http://:secret@localhost", "http://fixture:@localhost", "http://localhost?auth=basic", "http://localhost?auth=token",
		"http://localhost/select/42%3A7/prometheus", "http://localhost/select/042:7/prometheus", "http://localhost/select/4294967296:7/prometheus",
		"http://localhost/prometheus?api_path=/other", "http://localhost/prometheus?lookback=7d&lookback=1h", "http://localhost?lookback=0h", "http://localhost?lookback=7d%0a",
		"http://localhost?password=secret", "http://localhost?connect_timeout=121", "http://localhost?request_timeout=601", "http://localhost?request_timeout=040",
		"http://localhost?ca_file=ca.pem", "https://localhost?sslmode=require&server_name=other", "https://localhost?client_key_file=key.pem",
		"http://localhost/prometheus#secret", "http://localhost/prometheus/../other", "http://localhost//prometheus", "http://localhost:", "http://::1/", "http://localhost:0/",
		"http://fixture:%00@localhost", "http://fixture:%ff@localhost", "http://localhost?", "mysql://fixture:secret@localhost",
	} {
		got, err := connections.ParseVictoriaMetricsURI(raw)
		if err == nil || err != connections.ErrURIOptions || got.Password != "" || got.Profile.Kind != "" {
			t.Fatal("ambiguous URI accepted or raw settings leaked")
		}
	}
}

func TestVictoriaMetricsProfileRejectsForeignPolicyAndImplicitAuthChanges(t *testing.T) {
	p, err := connections.Defaults(connections.VictoriaMetrics)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "original"
	p.Username = " original "
	p.VictoriaMetricsOptions.Auth = "basic"
	p.VictoriaMetricsOptions.APIPath = "/select/42:7/prometheus/"
	p.VictoriaMetricsOptions.Lookback = "7d"
	p, err = connections.NormalizeProfile(p)
	if err != nil || p.Username != " original " || p.VictoriaMetricsOptions.APIPath != "/select/42:7/prometheus" {
		t.Fatal("identity normalized incorrectly", err)
	}
	for _, mutate := range []func(*connections.Profile){
		func(p *connections.Profile) { p.VictoriaMetricsOptions.Auth = "" }, func(p *connections.Profile) { p.VictoriaMetricsOptions.Auth = "none" },
		func(p *connections.Profile) { p.VictoriaMetricsOptions.APIPath = "" }, func(p *connections.Profile) { p.VictoriaMetricsOptions.Lookback = "" },
		func(p *connections.Profile) { p.VictoriaMetricsOptions.Version = 2 }, func(p *connections.Profile) { p.VictoriaMetricsOptions.RequestTimeoutSeconds = 0 },
		func(p *connections.Profile) { p.Username = "fixture:tenant" }, func(p *connections.Profile) { p.Database = "metrics" }, func(p *connections.Profile) { p.Database = " " },
		func(p *connections.Profile) { p.Kind = connections.PostgreSQL }, func(p *connections.Profile) { p.MySQLAdvanced.Charset = "utf8mb4" },
		func(p *connections.Profile) { p.Host = "localhost/path" }, func(p *connections.Profile) { p.WeaviateOptions = connections.DefaultWeaviateOptions() },
		func(p *connections.Profile) { p.VictoriaMetricsOptions.CAFile = "ca.pem" }, func(p *connections.Profile) { p.ActiveVariant = "other" },
	} {
		bad := p
		mutate(&bad)
		if _, err := connections.NormalizeProfile(bad); err == nil {
			t.Fatal("unaccepted profile options accepted")
		}
	}
	// The internal profile boundary must not expose a partially wired chooser or
	// generic URI route before runtime/editor/native-desktop acceptance.
	if _, ok := connections.Describe(connections.VictoriaMetrics); ok {
		t.Fatal("descriptor published before UI acceptance")
	}
	if _, err := connections.ParseURI("victoriametrics://localhost"); err == nil {
		t.Fatal("generic URI published before UI acceptance")
	}
}
