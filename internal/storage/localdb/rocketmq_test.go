package localdb

import (
	"context"
	"github.com/nyakang/nyadb/internal/services/connections"
	"testing"
)

func TestRocketMQOptionsRoundTrip(t *testing.T) {
	db, err := Open(t.TempDir() + "/profiles.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := NewProfileStore(db)
	p, _ := connections.Defaults(connections.RocketMQ)
	p.Name = "RocketMQ"
	p.RocketMQOptions.Topic = "events"
	created, err := svc.Create(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.Get(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != connections.RocketMQ || got.RocketMQOptions.Topic != "events" {
		t.Fatalf("round trip: %+v", got)
	}
}
