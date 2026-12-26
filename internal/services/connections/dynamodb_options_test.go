package connections_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestDynamoDBPublicProfileAndURI(t *testing.T) {
	p, err := connections.Defaults(connections.DynamoDB)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "native"
	if _, err := connections.NormalizeProfile(p); err != nil {
		t.Fatalf("default profile invalid: %v", err)
	}
	if cfg, err := connections.DynamoDBProfileConfig(p); err != nil || cfg.Endpoint != "https://dynamodb.us-east-1.amazonaws.com:443" || cfg.AccessKeyID != "" {
		t.Fatalf("profile config: %#v %v", cfg, err)
	}
	got, err := connections.ParseURI("dynamodb://AKIAEXPLICIT:secret%2Bkey@dynamodb.eu-west-1.amazonaws.com")
	if err != nil {
		t.Fatal(err)
	}
	if got.Profile.Kind != connections.DynamoDB || got.Profile.Database != "eu-west-1" || got.Profile.Username != "AKIAEXPLICIT" || got.Password != "secret+key" || got.Profile.TLSMode != "verify-full" {
		t.Fatalf("URI identity changed: %#v password=%q", got.Profile, got.Password)
	}
	raw, _ := json.Marshal(got.Profile)
	if strings.Contains(string(raw), got.Password) {
		t.Fatal("secret entered persisted profile")
	}
	custom := p
	custom.Host, custom.Port, custom.Database, custom.Username = "127.0.0.1", 8000, "ap-southeast-1", "local"
	custom.TLSMode = "disable"
	custom, err = connections.NormalizeProfile(custom)
	if err != nil {
		t.Fatal(err)
	}
	got, err = connections.ParseDynamoDBURI("http://127.0.0.1:8000", custom)
	if err != nil || got.Profile.Database != "ap-southeast-1" || got.Profile.Username != "local" || got.Profile.TLSMode != "disable" {
		t.Fatalf("custom selected URI lost region or identity: %#v %v", got.Profile, err)
	}
	changed, err := connections.ParseDynamoDBURI("http://127.0.0.2:8000", custom)
	if err != nil || changed.Profile.Username != "" || changed.Profile.Database != "ap-southeast-1" {
		t.Fatalf("changed endpoint inherited old identity: %#v %v", changed.Profile, err)
	}
	local, err := connections.ParseURI("dynamodb://local-user:local-secret@127.0.0.1:8000?region=us-east-1&sslmode=disable")
	if err != nil || local.Profile.TLSMode != "disable" || local.Profile.Port != 8000 || local.Password != "local-secret" {
		t.Fatalf("local DynamoDB URI rejected: %#v password=%q err=%v", local.Profile, local.Password, err)
	}
}

func TestDynamoDBPublicProfileRejectsUnsafeSettings(t *testing.T) {
	p, _ := connections.Defaults(connections.DynamoDB)
	p.Name = "native"
	for _, mutate := range []func(*connections.Profile){
		func(p *connections.Profile) { p.DynamoDBOptions.Version = 2 },
		func(p *connections.Profile) { p.DynamoDBOptions.ConnectTimeoutSeconds = 0 },
		func(p *connections.Profile) { p.Host = "https://localhost" },
		func(p *connections.Profile) { p.TLSMode = "require" },
		func(p *connections.Profile) { p.DynamoDBOptions.CAFile = "relative.pem" },
		func(p *connections.Profile) { p.Database = "us-east-1/other" },
		func(p *connections.Profile) { p.DynamoDBOptions.ServerName = "bad:name" },
		func(p *connections.Profile) { p.MySQLAdvanced.Charset = "utf8mb4" },
	} {
		bad := p
		mutate(&bad)
		if _, err := connections.NormalizeProfile(bad); err == nil {
			t.Fatal("unsafe DynamoDB profile accepted")
		}
	}
	for _, raw := range []string{"dynamodb://localhost:8000?sslmode=disable&ca_file=/tmp/ca.pem", "dynamodb://localhost:8000?unknown=1", "dynamodb://localhost:8000/path", "https://localhost:8000"} {
		if _, err := connections.ParseURI(raw); err == nil {
			t.Fatalf("unsupported DynamoDB URI accepted: %s", raw)
		}
	}
}
