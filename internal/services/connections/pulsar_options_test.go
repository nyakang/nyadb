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
	imp, err := connections.ParseURI("pulsars://localhost:6651/events?ca_cert_path=%2Ftmp%2Fpulsar-ca.pem&server_name=broker.example")
	if err != nil {
		t.Fatal(err)
	}
	if imp.Profile.Kind != connections.Pulsar || imp.Profile.PulsarOptions.Topic != "events" || imp.Profile.PulsarOptions.CAFile != "/tmp/pulsar-ca.pem" || imp.Profile.PulsarOptions.ServerName != "broker.example" {
		t.Fatalf("uri: %+v", imp)
	}
	imp.Profile.PulsarOptions.InsecureSkipVerify = true
	if _, err = connections.NormalizeProfile(imp.Profile); err != nil {
		t.Fatal(err)
	}
	imp.Profile.TLSMode = "verify-full"
	if _, err = connections.NormalizeProfile(imp.Profile); err == nil {
		t.Fatal("verify-full accepted certificate bypass")
	}
}
