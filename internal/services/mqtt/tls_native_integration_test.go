package mqtt

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestNativeMQTTTLSCAAndMessageFixture(t *testing.T) {
	if os.Getenv("NYADB_MQTT_TLS_IT") != "1" {
		t.Skip("requires explicit disposable TLS MQTT broker")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_MQTT_TLS_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_MQTT_TLS_PORT required")
	}
	ca := os.Getenv("NYADB_MQTT_CA_FILE")
	if ca == "" {
		t.Fatal("NYADB_MQTT_CA_FILE required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p, _ := connections.Defaults(connections.MQTT)
	p.ID = 907
	p.Name = "MQTT TLS fixture"
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
	p.TLSMode = "verify-full"
	p.MQTTOptions.CAFile = ca
	p.MQTTOptions.ClientID = fmt.Sprintf("nyadb-tls-sub-%d", time.Now().UnixNano())
	subRaw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal("TLS subscriber connection: ", err)
	}
	sub := subRaw.(*Session)
	defer sub.Close()
	p.ID++
	p.MQTTOptions.ClientID = fmt.Sprintf("nyadb-tls-pub-%d", time.Now().UnixNano())
	pubRaw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal("TLS publisher connection: ", err)
	}
	pub := pubRaw.(*Session)
	defer pub.Close()
	topic := fmt.Sprintf("nyadb/tls/%d", time.Now().UnixNano())
	if err := sub.Subscribe(ctx, topic); err != nil {
		t.Fatal("TLS subscribe: ", err)
	}
	if err := pub.Publish(ctx, topic, []byte("TLS payload"), false); err != nil {
		t.Fatal("TLS publish: ", err)
	}
	gotTopic, gotPayload, err := sub.Receive(ctx)
	if err != nil || gotTopic != topic || string(gotPayload) != "TLS payload" {
		t.Fatalf("TLS receive: %q %q %v", gotTopic, gotPayload, err)
	}
}

