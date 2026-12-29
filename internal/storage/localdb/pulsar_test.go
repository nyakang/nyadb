package localdb

import (
	"context"
	"github.com/nyakang/nyadb/internal/services/connections"
	"testing"
)

func TestPulsarProfileOptionsRoundTrip(t *testing.T) {
	db, err := Open(t.TempDir() + "/profiles.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewProfileStore(db)
	p, err := connections.Defaults(connections.Pulsar)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "Pulsar profile"
	p.PulsarOptions.Topic = "events"
	p.PulsarOptions.Subscription = "console"
	p.TLSMode = "require"
	p.PulsarOptions.CAFile = "/tmp/pulsar-ca.pem"
	p.PulsarOptions.ClientCertFile = "/tmp/pulsar-client.crt"
	p.PulsarOptions.ClientKeyFile = "/tmp/pulsar-client.key"
	p.PulsarOptions.ServerName = "broker.example"
	created, err := store.Create(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != connections.Pulsar || got.PulsarOptions != p.PulsarOptions {
		t.Fatalf("options changed: got=%+v want=%+v", got.PulsarOptions, p.PulsarOptions)
	}
}
