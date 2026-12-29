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
	parsed, err := connections.ParseURI("amqps://guest:secret@localhost:5671/%2F?ca_cert_path=%2Ftmp%2Fca.pem&server_name=broker.example")
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Profile.Kind != connections.RabbitMQ || parsed.Profile.RabbitMQOptions.VHost != "/" || parsed.Profile.RabbitMQOptions.CAFile != "/tmp/ca.pem" || parsed.Password != "secret" || parsed.Profile.Username != "guest" {
		t.Fatalf("unexpected URI import: %+v password=%q", parsed.Profile, parsed.Password)
	}
}
