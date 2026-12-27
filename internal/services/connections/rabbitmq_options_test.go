package connections_test

import (
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestRabbitMQDefaultsAndURIKeepVHostAndCredentialsTemporary(t *testing.T) {
	p, err := connections.Defaults(connections.RabbitMQ)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "RabbitMQ"
	p, err = connections.NormalizeProfile(p)
	if err != nil || p.RabbitMQOptions.VHost != "/" || p.RabbitMQOptions.ManagementPort != 15672 {
		t.Fatalf("defaults invalid: %+v %v", p, err)
	}
	parsed, err := connections.ParseURI("amqp://guest:secret@localhost:5672/%2F")
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Profile.Kind != connections.RabbitMQ || parsed.Profile.RabbitMQOptions.VHost != "/" || parsed.Password != "secret" || parsed.Profile.Username != "guest" {
		t.Fatalf("unexpected URI import: %+v password=%q", parsed.Profile, parsed.Password)
	}
}
