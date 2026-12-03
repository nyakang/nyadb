package connections_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestMilvusURIKeepsNativeDatabasePrincipalAndSeparatePassword(t *testing.T) {
	got, err := connections.ParseURI("milvus://reader:s%40cret@[::1]:19540/original?sslmode=verify-full&ca_file=%2Ffixture%2Fca.pem&server_name=milvus.fixture&client_cert_file=%2Ffixture%2Fclient.pem&client_key_file=%2Ffixture%2Fclient.key&connect_timeout=3&request_timeout=12")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := connections.MilvusProfileConfig(got.Profile)
	if err != nil || cfg.Endpoint != "https://[::1]:19540" || cfg.Database != "original" || cfg.Username != "reader" || got.Password != "s@cret" || cfg.RequestTimeoutSeconds != 12 || cfg.ConnectTimeoutSeconds != 3 || cfg.ClientKeyFile != "/fixture/client.key" {
		t.Fatal("URI altered native identity/transport", err)
	}
	raw, _ := json.Marshal(got.Profile)
	if strings.Contains(string(raw), "s@cret") || strings.Contains(string(raw), "s%40cret") {
		t.Fatal("profile retained password")
	}
	for _, uri := range []string{"milvus://localhost", "milvus://:ignored@localhost/default"} {
		anonymous, err := connections.ParseURI(uri)
		if err != nil || anonymous.Profile.MilvusOptions.Auth != "none" || anonymous.Profile.Username != "" || anonymous.Password != "" || anonymous.Profile.Database != "default" || anonymous.Profile.Port != 19530 {
			t.Fatal("anonymous URI did not suppress native authentication", err)
		}
	}
	for _, uri := range []string{
		"milvus://reader:password@localhost/default/path", "milvus://localhost/default?token=secret",
		"milvus://localhost/default?sslmode=disable&ca_file=/ca", "milvus://localhost/default?sslmode=require&server_name=native.local",
		"milvus://localhost/default?sslmode=verify-full&client_cert_file=/cert", "milvus://localhost/default?request_timeout=1&request_timeout=2",
		"milvus://localhost/default?request_timeout=0", "milvus://localhost/default?request_timeout=601", "milvus://localhost:0/default",
		"milvus://user%3Aother:secret@localhost/default", "milvus://localhost/default#other", "milvus://localhost/default?auth=none",
	} {
		if _, err := connections.ParseURI(uri); err == nil {
			t.Fatalf("ambiguous or unsupported URI accepted: %q", uri)
		}
	}
}

func TestMilvusPublicProfileRejectsForeignOptionsAndContradictoryAuth(t *testing.T) {
	p, _ := connections.Defaults(connections.Milvus)
	p.Name = "original"
	for _, change := range []func(*connections.Profile){
		func(p *connections.Profile) { p.Username = "root" },
		func(p *connections.Profile) { p.MilvusOptions.Auth = "password" },
		func(p *connections.Profile) { p.MilvusOptions.Auth = "basic" },
		func(p *connections.Profile) { p.MilvusOptions.Version = 2 },
		func(p *connections.Profile) { p.MilvusOptions.RequestTimeoutSeconds = 0 },
		func(p *connections.Profile) { p.WeaviateOptions = connections.DefaultWeaviateOptions() },
		func(p *connections.Profile) { p.Host = "localhost/path" },
	} {
		other := p
		change(&other)
		if _, err := connections.NormalizeProfile(other); err == nil {
			t.Fatal("invalid Milvus profile accepted")
		}
	}
	other, _ := connections.Defaults(connections.Weaviate)
	other.Name, other.MilvusOptions = "foreign", p.MilvusOptions
	if _, err := connections.NormalizeProfile(other); err == nil {
		t.Fatal("foreign profile accepted Milvus policy")
	}
	d, ok := connections.Describe(connections.Milvus)
	if !ok || d.Dialect != "milvus" || d.DefaultPort != 19530 || !p.Kind.IsREST() || !d.Capabilities.EditableTables || d.Capabilities.Transactions || d.Capabilities.Export || d.Capabilities.DesignTables {
		t.Fatal("descriptor advertises unsupported SQL/export semantics")
	}
}
