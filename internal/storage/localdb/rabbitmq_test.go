package localdb

import (
	"context"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestRabbitMQProfileOptionsRoundTrip(t *testing.T) {
	db, err := Open(t.TempDir() + "/profiles.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewProfileStore(db)
	p, err := connections.Defaults(connections.RabbitMQ)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "RabbitMQ profile"
	p.RabbitMQOptions.VHost = "tenant"
	p.RabbitMQOptions.Queue = "events"
	p.RabbitMQOptions.RoutingKey = "events.created"
	created, err := store.Create(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != connections.RabbitMQ || got.RabbitMQOptions != p.RabbitMQOptions {
		t.Fatalf("RabbitMQ options changed during persistence: got=%+v want=%+v", got.RabbitMQOptions, p.RabbitMQOptions)
	}
}
