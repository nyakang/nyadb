package connections_test

import (
	"github.com/nyakang/nyadb/internal/services/connections"
	"testing"
)

func TestRocketMQDefaultsAndURI(t *testing.T) {
	p, err := connections.Defaults(connections.RocketMQ)
	if err != nil {
		t.Fatal(err)
	}
	if p.Port != 9876 || p.RocketMQOptions.NameServerPort != 9876 || p.RocketMQOptions.Topic == "" {
		t.Fatalf("defaults: %+v", p)
	}
	imp, err := connections.ParseURI("rocketmq://user:secret@localhost:9876/events")
	if err != nil {
		t.Fatal(err)
	}
	if imp.Profile.Kind != connections.RocketMQ || imp.Profile.RocketMQOptions.Topic != "events" || imp.Password != "secret" {
		t.Fatalf("uri: %+v", imp)
	}
}
