package connections_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestInfluxDBURIKeepsVersionLanguageIdentityAndCredentialsSeparate(t *testing.T) {
	for _, tc := range []struct {
		name, uri, language, auth, database, username, secret, organization string
		server                                                              int
	}{
		{"legacy", "influxdb://localhost/proxy?database=original", "influxql", "none", "original", "", "", "", 1},
		{"basic", "influxdb://researcher:original-password@localhost/proxy?db=original", "influxql", "basic", "original", "researcher", "original-password", "", 1},
		{"basic-empty-password", "influxdb://researcher:@localhost/proxy?db=original", "influxql", "basic", "original", "researcher", "", "", 1},
		{"flux-token", "influxdb://localhost/proxy?version=2&bucket=original&org=original+org&token=original-token", "flux", "token", "original", "", "original-token", "original org", 2},
		{"flux-userinfo", "influxdb://original-token@localhost/proxy?version=2&database=original&org=original+org", "flux", "token", "original", "", "original-token", "original org", 2},
		{"dbrp", "influxdb://:original-token@localhost/proxy?version=2&language=influxql&db=mapped&org=original+org", "influxql", "token", "mapped", "", "original-token", "original org", 2},
		{"prompt-token", "influxdb://localhost/proxy?version=2&org=original+org", "flux", "token", "", "", "", "original org", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := connections.ParseInfluxDBURI(tc.uri + "&trace=original&sslmode=verify-full&server_name=influx.native&ca_file=ca.pem&connect_timeout=11&request_timeout=41")
			if err != nil {
				t.Fatal(err)
			}
			p, o := got.Profile, got.Profile.InfluxDBOptions
			cfg, err := connections.InfluxDBProfileConfig(p)
			if err != nil || o.Version != 1 || o.ServerVersion != tc.server || o.Language != tc.language || o.Auth != tc.auth ||
				cfg.Version != tc.server || cfg.Endpoint != "https://localhost:8086" || cfg.Database != tc.database || cfg.Username != tc.username ||
				cfg.Organization != tc.organization || got.Password != tc.secret || cfg.APIPath != "/proxy" || cfg.URLParams != "trace=original" ||
				cfg.CAFile != "ca.pem" || cfg.ServerName != "influx.native" || cfg.ConnectTimeoutSeconds != 11 || cfg.RequestTimeoutSeconds != 41 {
				t.Fatal("original native target changed", err)
			}
			serialized, err := json.Marshal(p)
			if err != nil || tc.secret != "" && strings.Contains(string(serialized), tc.secret) {
				t.Fatal("credential entered profile")
			}
		})
	}
	for _, uri := range []string{"influxdb://[::1]:8087/?basePath=/proxy", "influxdb://localhost", "influxdb://localhost/?base_path=/proxy"} {
		if _, err := connections.ParseInfluxDBURI(uri); err != nil {
			t.Fatal("valid native URI rejected", err)
		}
	}
}

func TestInfluxDBURIRejectsAmbiguousModesAndTransport(t *testing.T) {
	for _, suffix := range []string{
		"?version=3", "?version=0", "?version=02", "?version=2", "?org=other", "?language=flux", "?language=sql", "?token=private", "?auth=basic", "?auth=token", "?auth=", "?Version=2", "?version=1&version=2", "?version=1&Version=2", "?auth=none&auth=basic",
		"?version=2&org=original&auth=none", "?version=2&org=original&auth=basic", "?version=2&org=original&language=sql", "?version=2&org=original&db=mapped", "?version=2&org=original&language=influxql&bucket=original",
		"?bucket=original", "?database=one&db=two", "?database=one&bucket=two", "?database=one&database=two", "?db=one&bucket=two", "?database=%20original", "?version=2&org=%20original", "?version=2&org=original&token=bad%0Asecret", "?version=2&org=original&token=bad+secret",
		"/prefix?basePath=/other", "?basePath=/one&base_path=/two", "/a/../b", "/a//b", "/%2Fsecret", "?q=SELECT", "?u=user", "?p=secret", "?authorization=secret", "?OrgID=other", "?bucketid=other", "?chunked=true", "?dialect=other", "?trace=one&trace=two",
		"?ca_file=ca.pem", "?sslmode=require&server_name=other", "?sslmode=require&ca_file=ca.pem", "?sslmode=prefer", "?client_cert_file=cert.pem", "?client_key_file=key.pem", "?ssh=host", "?proxy=host", "?connect_timeout=0", "?request_timeout=601", "?connect_timeout=121", "?connect_timeout=01", "?trace=%0A", "?", "#", "#fragment", ":0", ":65536", ":", ":abc",
	} {
		t.Run(suffix, func(t *testing.T) {
			if _, err := connections.ParseInfluxDBURI("influxdb://localhost" + suffix); err == nil {
				t.Fatal("ambiguous/unsupported URI accepted")
			}
		})
	}
	for _, uri := range []string{
		"influxdb://user:private@localhost?auth=none", "influxdb://:private@localhost", "influxdb://user:private@localhost?version=2&org=original", "influxdb://private@localhost?version=2&org=original&token=second", "influxdb://:private@localhost?version=2&org=original&auth=none", "influxdb://localhost?version=2&org=original&token=private&auth=none", "influxdb3://localhost", "http://localhost", "influxdb://::1/", "influxdb:localhost",
	} {
		if _, err := connections.ParseInfluxDBURI(uri); err == nil {
			t.Fatal("incompatible native credentials accepted")
		}
	}
}

func TestInfluxDBProfileRejectsPartialModesAndForeignSettings(t *testing.T) {
	p, err := connections.Defaults(connections.InfluxDB)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "original"
	for _, mutate := range []func(*connections.Profile){
		func(p *connections.Profile) { p.InfluxDBOptions.Version = 0 },
		func(p *connections.Profile) { p.InfluxDBOptions.Version = 2 },
		func(p *connections.Profile) { p.InfluxDBOptions.ServerVersion = 0 },
		func(p *connections.Profile) { p.InfluxDBOptions.ServerVersion = 2 },
		func(p *connections.Profile) { p.InfluxDBOptions.ServerVersion = 3 },
		func(p *connections.Profile) { p.InfluxDBOptions.Language = "" },
		func(p *connections.Profile) { p.InfluxDBOptions.Language = "flux" },
		func(p *connections.Profile) { p.InfluxDBOptions.Auth = "" },
		func(p *connections.Profile) { p.InfluxDBOptions.Auth = "basic" },
		func(p *connections.Profile) { p.InfluxDBOptions.Auth = "token" },
		func(p *connections.Profile) { p.InfluxDBOptions.Organization = "unexpected" },
		func(p *connections.Profile) { p.InfluxDBOptions.ConnectTimeoutSeconds = 0 },
		func(p *connections.Profile) { p.InfluxDBOptions.RequestTimeoutSeconds = 601 },
		func(p *connections.Profile) { p.InfluxDBOptions.URLParams = "token=private" },
		func(p *connections.Profile) { p.InfluxDBOptions.APIPath = "/../other" },
		func(p *connections.Profile) { p.Database = " original" },
		func(p *connections.Profile) { p.Username = " " },
		func(p *connections.Profile) { p.MySQLAdvanced.Charset = "utf8mb4" },
		func(p *connections.Profile) { p.InfluxDB3Options = connections.DefaultInfluxDB3Options() },
		func(p *connections.Profile) { p.PostgreSQLOptions = connections.DefaultPostgreSQLOptions() },
		func(p *connections.Profile) { p.Kind = connections.InfluxDB3 },
		func(p *connections.Profile) { p.Kind = connections.PostgreSQL },
	} {
		bad := p
		mutate(&bad)
		if _, err := connections.NormalizeProfile(bad); err == nil {
			t.Fatal("invalid profile accepted")
		}
	}
	p.InfluxDBOptions = connections.InfluxDBOptions{}
	got, err := connections.NormalizeProfile(p)
	if err != nil || got.InfluxDBOptions != connections.DefaultInfluxDBOptions() {
		t.Fatal("absent profile options lost legacy V1 defaults", err)
	}
	if _, err := connections.NormalizeInfluxDBConfig(connections.InfluxDBConfig{Endpoint: "http://localhost:8086"}); err == nil {
		t.Fatal("internal native config silently inferred version")
	}
}
