package localdb

import (
	"context"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestKafkaProfileOptionsRoundTrip(t *testing.T) {
	db, err := Open(t.TempDir() + "/profiles.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	p, err := connections.Defaults(connections.Kafka)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "Kafka profile"
	p.KafkaOptions.Topic, p.KafkaOptions.GroupID = "events", "reader"
	p.TLSMode = "require"
	p.KafkaOptions.CAFile = "/tmp/kafka-ca.pem"
	p.KafkaOptions.ClientCertFile = "/tmp/kafka-client.crt"
	p.KafkaOptions.ClientKeyFile = "/tmp/kafka-client.key"
	p.KafkaOptions.ServerName = "broker.example"
	p.KafkaOptions.SASLMechanism = "scram-sha-256"
	created, err := NewProfileStore(db).Create(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := NewProfileStore(db).Get(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != connections.Kafka || got.KafkaOptions != p.KafkaOptions {
		t.Fatalf("Kafka options changed: got=%+v want=%+v", got.KafkaOptions, p.KafkaOptions)
	}
}
