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
