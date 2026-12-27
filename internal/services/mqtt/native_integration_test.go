package mqtt

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestNativeMQTTBrokerConnectAndRecoveryFixture(t *testing.T) {
	if os.Getenv("NYADB_MQTT_IT") != "1" {
		t.Skip("requires explicit disposable MQTT broker")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_MQTT_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_MQTT_PORT required")
	}
	p, _ := connections.Defaults(connections.MQTT)
	p.ID = 901
	p.Name = "MQTT fixture"
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	if s.ProfileID() != p.ID || s.Capabilities().Query || s.Capabilities().Metadata {
		t.Fatal("MQTT advertised unsupported database capabilities")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal("close must be idempotent: ", err)
	}
	recovered, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal("explicit recovery failed: ", err)
	}
	_ = recovered.Close()
}

func TestNativeMQTTProtocolVersionsFixture(t *testing.T) {
	if os.Getenv("NYADB_MQTT_IT") != "1" {
		t.Skip("requires explicit disposable MQTT broker")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_MQTT_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_MQTT_PORT required")
	}
	for i, version := range []string{"v3", "v4", "v5"} {
		p, _ := connections.Defaults(connections.MQTT)
		p.ID = int64(920 + i)
		p.Name = "MQTT protocol " + version
		p.Host = "127.0.0.1"
		p.Port = uint16(port)
		p.MQTTOptions.ProtocolVersion = version
		p.MQTTOptions.ClientID = "nyadb-" + version
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		s, err := OpenSession(ctx, p, "")
		cancel()
		if err != nil {
			t.Fatalf("%s connect: %v", version, err)
		}
		if err := s.Close(); err != nil {
			t.Fatalf("%s close: %v", version, err)
		}
	}
}
