package connections_test

import (
	"github.com/nyakang/nyadb/internal/services/connections"
	"strings"
	"testing"
)

func TestMQTTDefaultsURIAndValidation(t *testing.T) {
	p, err := connections.Defaults(connections.MQTT)
	if err != nil || p.Port != 1883 || p.Host != "localhost" || p.TLSMode != "disable" {
		t.Fatalf("defaults: %+v %v", p, err)
	}
	u, err := connections.ParseURI("mqtt://user:secret@127.0.0.1:1883")
	if err != nil || u.Profile.Kind != connections.MQTT || u.Profile.Username != "user" || u.Password != "secret" || u.Profile.TLSMode != "disable" {
		t.Fatalf("mqtt URI: %+v %v", u, err)
	}
	tls, err := connections.ParseURI("mqtts://user:secret@[::1]:8883")
	if err != nil || tls.Profile.Kind != connections.MQTT || tls.Profile.TLSMode != "require" || tls.Profile.Host != "::1" {
		t.Fatalf("mqtts URI: %+v %v", tls, err)
	}
	if _, err := connections.ParseURI("mqtt://host/topic"); err == nil {
		t.Fatal("MQTT topic path must not become a connection profile")
	}
	p.Name = "fixture"
	p.Host = "bad host"
	if _, err := connections.NormalizeProfile(p); err == nil || !strings.Contains(err.Error(), "MQTT") {
		t.Fatal("invalid MQTT host accepted: ", err)
	}
}

func TestMQTTWebSocketOptions(t *testing.T) {
	p, err := connections.Defaults(connections.MQTT)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "MQTT websocket"
	p.MQTTOptions.Transport = "websocket"
	p.MQTTOptions.WebSocketPath = "/mqtt"
	if _, err := connections.NormalizeProfile(p); err != nil {
		t.Fatal("websocket MQTT profile rejected: ", err)
	}
	p.MQTTOptions.WebSocketPath = "mqtt"
	if _, err := connections.NormalizeProfile(p); err == nil {
		t.Fatal("websocket path without a leading slash accepted")
	}
	p.MQTTOptions.WebSocketPath = "/mqtt"
	p.MQTTOptions.ClientCertFile = "/tmp/client.crt"
	if _, err := connections.NormalizeProfile(p); err == nil {
		t.Fatal("certificate without a matching key accepted")
	}
	p.MQTTOptions.ClientKeyFile = "/tmp/client.key"
	if _, err := connections.NormalizeProfile(p); err == nil {
		t.Fatal("certificate files accepted with TLS disabled")
	}
	p.TLSMode = "require"
	if _, err := connections.NormalizeProfile(p); err != nil {
		t.Fatal("certificate files rejected with TLS enabled: ", err)
	}
}
