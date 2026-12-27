package connections_test

import (
	"github.com/nyakang/nyadb/internal/services/connections"
	"testing"
)

func TestPulsarDefaultsAndURI(t *testing.T) {
	p, err := connections.Defaults(connections.Pulsar)
	if err != nil {
		t.Fatal(err)
	}
	if p.Port != 6650 || p.PulsarOptions.AdminPort != 8080 || p.PulsarOptions.Tenant != "public" {
		t.Fatalf("defaults: %+v", p)
	}
	imp, err := connections.ParseURI("pulsar://localhost:6650/events")
	if err != nil {
		t.Fatal(err)
	}
	if imp.Profile.Kind != connections.Pulsar || imp.Profile.PulsarOptions.Topic != "events" {
		t.Fatalf("uri: %+v", imp)
	}
}
