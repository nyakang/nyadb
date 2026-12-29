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
	parsed, err := connections.ParseURI("kafka://localhost:9092/events?sslmode=require&ca_cert_path=%2Ftmp%2Fca.pem&server_name=broker.example&sasl_mechanism=plain")
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Profile.Kind != connections.Kafka || parsed.Profile.KafkaOptions.Topic != "events" || parsed.Profile.KafkaOptions.CAFile != "/tmp/ca.pem" || parsed.Profile.KafkaOptions.ServerName != "broker.example" || parsed.Profile.KafkaOptions.SASLMechanism != "plain" {
		t.Fatalf("unexpected URI profile %+v", parsed.Profile)
	}
	parsed.Profile.KafkaOptions.InsecureSkipVerify = true
	if _, err = connections.NormalizeProfile(parsed.Profile); err != nil {
		t.Fatal(err)
	}
	parsed.Profile.TLSMode = "verify-full"
	if _, err = connections.NormalizeProfile(parsed.Profile); err == nil {
		t.Fatal("verify-full accepted insecure certificate bypass")
	}
}
