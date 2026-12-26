package connectioneditor

import (
	"context"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestDynamoDBEditorPersistsPublicTransportAndVaultCredentials(t *testing.T) {
	s, _, service, _ := profileTestState(t)
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	if err := s.OpenNew(connections.DynamoDB, ""); err != nil {
		t.Fatal(err)
	}
	s.connectionDraft.Name = "DynamoDB local"
	s.connectionDraft.Host = "127.0.0.1"
	s.connectionDraft.Port = 8000
	s.connectionDraft.Database = "us-east-1"
	s.connectionDraft.Username = "local-user"
	s.connectionDraft.TLSMode = "disable"
	s.connectionSecret = "local-secret"
	s.dynamodbSessionToken = "local-token"
	s.connectionSavePassword = true
	s.Save()
	if s.Error() != "" {
		t.Fatal(s.Error())
	}
	profiles, err := service.List(context.Background())
	if err != nil || len(profiles) != 1 {
		t.Fatalf("profiles: %v", err)
	}
	if profiles[0].Kind != connections.DynamoDB || profiles[0].Username != "local-user" || profiles[0].DynamoDBOptions.Version != 1 {
		t.Fatalf("public DynamoDB profile was not persisted: %+v", profiles[0])
	}
	encoded, found, err := vault.Get(profiles[0].ID, "")
	if err != nil || !found {
		t.Fatalf("DynamoDB credential was not saved: found=%v err=%v", found, err)
	}
	secret, token, err := connections.DecodeDynamoDBCredentials(encoded)
	if err != nil || secret != "local-secret" || token != "local-token" {
		t.Fatalf("DynamoDB credential encoding mismatch: %q %q %v", secret, token, err)
	}
	s.OpenProfile(profiles[0])
	if s.connectionSecret != "local-secret" || s.dynamodbSessionToken != "local-token" || !s.connectionSavePassword {
		t.Fatal("DynamoDB credentials were not restored to the transient editor")
	}
	s.Close()
	if s.connectionSecret != "" || s.dynamodbSessionToken != "" {
		t.Fatal("DynamoDB credentials survived editor close")
	}
}

func TestDynamoDBEditorURISelectedEndpointDoesNotReuseCredential(t *testing.T) {
	s := New(Dependencies{})
	defer s.Close()
	s.connectionDraft = connections.Profile{Kind: connections.DynamoDB, Host: "127.0.0.1", Port: 8000, Database: "us-east-1", Username: "local-user", TLSMode: "disable", DynamoDBOptions: connections.DefaultDynamoDBOptions()}
	s.uriReturn = true
	parsed, err := s.parseURI("http://127.0.0.1:9000")
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Profile.Kind != connections.DynamoDB || parsed.Profile.Port != 9000 || parsed.Profile.Username != "" || parsed.Password != "" {
		t.Fatalf("selected DynamoDB endpoint reused identity or credentials: %+v password=%q", parsed.Profile, parsed.Password)
	}
}
