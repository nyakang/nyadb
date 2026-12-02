package connections_test

import (
	"encoding/json"
	"github.com/nyakang/nyadb/internal/services/connections"
	"strings"
	"testing"
)

func TestInfluxDB3URIPreservesProxyDatabaseAndSeparateCredential(t *testing.T) {
	for _, user := range []string{"original-token@", ":original-token@"} {
		parsed, err := connections.ParseURI("influxdb3://" + user + "localhost:8182/proxy/native?database=original151&trace=one&sslmode=verify-full&ca_file=ca.pem&server_name=influx.native")
		if err != nil {
			t.Fatal(err)
		}
		p := parsed.Profile
		cfg, err := connections.InfluxDB3ProfileConfig(p)
		if err != nil || parsed.Password != "original-token" || p.Username != "" || cfg.Endpoint != "https://localhost:8182" || cfg.Database != "original151" || cfg.APIPath != "/proxy/native" || cfg.URLParams != "trace=one" || cfg.Auth != "token" {
			t.Fatal("URI changed original scope", err)
		}
		data, _ := json.Marshal(p)
		if strings.Contains(string(data), parsed.Password) {
			t.Fatal("token entered profile")
		}
	}
	for _, raw := range []string{"influxdb3://localhost/proxy", "influxdb3://localhost?auth=token", "influxdb3://localhost?basePath=/proxy&trace=one", "influxdb3://[::1]:8181/?token=original-token"} {
		if _, err := connections.ParseURI(raw); err != nil {
			t.Fatal("native URI rejected", err)
		}
	}
	for _, raw := range []string{
		"influxdb3://user:token@localhost", "influxdb3://token@localhost?token=second", "influxdb3://localhost?token=secret&auth=none", "influxdb3://localhost?token=bad%0Asecret", "influxdb3://localhost/path?basePath=/other", "influxdb3://localhost?basePath=/one&base_path=/two", "influxdb3://localhost/a/../b", "influxdb3://localhost?auth=token&auth=none", "influxdb3://localhost?database=one&database=two", "influxdb3://localhost?q=SELECT1", "influxdb3://localhost?authorization=secret", "influxdb3://localhost?request_timeout=601", "influxdb3://localhost?ca_file=ca.pem", "influxdb3://localhost?sslmode=require&server_name=other", "influxdb3://localhost?client_cert_file=cert.pem", "influxdb3://localhost?database=%20original", "influxdb3://localhost#fragment",
	} {
		if _, err := connections.ParseURI(raw); err == nil {
			t.Fatal("ambiguous or unsupported URI accepted", raw)
		}
	}
}
func TestInfluxDB3ProfileRejectsForeignOptionsAndAuthDowngrade(t *testing.T) {
	p, _ := connections.Defaults(connections.InfluxDB3)
	p.Name = "native"
	for _, mutate := range []func(*connections.Profile){
		func(p *connections.Profile) { p.InfluxDB3Options.Auth = "" }, func(p *connections.Profile) { p.InfluxDB3Options.Version = 2 }, func(p *connections.Profile) { p.InfluxDB3Options.RequestTimeoutSeconds = 0 }, func(p *connections.Profile) { p.Kind = connections.PostgreSQL }, func(p *connections.Profile) { p.Username = " " }, func(p *connections.Profile) { p.Database = " original" }, func(p *connections.Profile) { p.MySQLAdvanced.Charset = "utf8mb4" }, func(p *connections.Profile) { p.InfluxDB3Options.URLParams = "token=secret" }, func(p *connections.Profile) { p.InfluxDB3Options.APIPath = "/../other" },
	} {
		bad := p
		mutate(&bad)
		if _, err := connections.NormalizeProfile(bad); err == nil {
			t.Fatal("invalid native profile accepted")
		}
	}
	d, ok := connections.Describe(connections.InfluxDB3)
	if !ok || d.Dialect != "influxdb3" || !d.Capabilities.Documents || !d.Capabilities.Export || d.Capabilities.EditableTables || d.Capabilities.Import {
		t.Fatal("unsupported capabilities exposed")
	}
	if connections.InfluxDB3.IsREST() {
		t.Fatal("native SQL assigned REST command editor")
	}
}
