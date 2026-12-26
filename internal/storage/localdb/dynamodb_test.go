package localdb

import (
	"context"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestDynamoDBSavedProfileRestartAndStrictEnvelope(t *testing.T) {
	store, path, db := openStore(t)
	ctx := context.Background()
	p, _ := connections.Defaults(connections.DynamoDB)
	p.Name = "native"
	p.DynamoDBOptions.ServerName = "dynamodb.local"
	created, err := store.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	valid, err := encodeProfileOptions(created)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store = NewProfileStore(db)
	got, err := store.Get(ctx, created.ID)
	if err != nil || got.DynamoDBOptions != created.DynamoDBOptions || got.Username != "" || got.Database != "us-east-1" {
		t.Fatalf("restart lost DynamoDB settings: %#v %v", got, err)
	}
	invalid := []string{"", "{}", valid + " {}"}
	for _, replacement := range [][2]string{
		{`"version":1`, `"version":2`},
		{`"dynamodb":{`, `"dynamodb":{"token":"private",`},
		{`"kind":"dynamodb"`, `"kind":"postgresql"`},
		{`"server_name":"dynamodb.local"`, `"server_name":null`},
	} {
		raw := strings.Replace(valid, replacement[0], replacement[1], 1)
		if raw == valid {
			t.Fatal("invalid fixture did not match")
		}
		invalid = append(invalid, raw)
	}
	for _, raw := range invalid {
		if _, err = db.Exec("UPDATE connection_profiles SET mysql_advanced_json=? WHERE id=?", raw, created.ID); err != nil {
			t.Fatal(err)
		}
		if _, err = store.Get(ctx, created.ID); err == nil {
			t.Fatal("damaged DynamoDB settings accepted")
		}
	}
}
