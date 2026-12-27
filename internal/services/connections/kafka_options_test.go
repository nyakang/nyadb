package connections_test

import (
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestKafkaDefaultsAndURI(t *testing.T) {
	p, err := connections.Defaults(connections.Kafka)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "Kafka"
	if _, err = connections.NormalizeProfile(p); err != nil {
		t.Fatal(err)
	}
	parsed, err := connections.ParseURI("kafka://localhost:9092/events")
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Profile.Kind != connections.Kafka || parsed.Profile.KafkaOptions.Topic != "events" {
		t.Fatalf("unexpected URI profile %+v", parsed.Profile)
	}
}
