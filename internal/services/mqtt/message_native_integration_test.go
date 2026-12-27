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

func TestNativeMQTTPublishSubscribeRoundTripFixture(t *testing.T) {
	if os.Getenv("NYADB_MQTT_IT") != "1" {
		t.Skip("requires explicit disposable MQTT broker")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_MQTT_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_MQTT_PORT required")
	}
	p, _ := connections.Defaults(connections.MQTT)
	p.ID = 905
	p.Name = "MQTT message fixture"
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
	p.MQTTOptions.ClientID = "nyadb-sub"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	subRaw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	sub := subRaw.(*Session)
	defer sub.Close()
	p.ID++
	p.MQTTOptions.ClientID = "nyadb-pub"
	pubRaw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	pub := pubRaw.(*Session)
	defer pub.Close()
	topic := fmt.Sprintf("nyadb/round/%d", time.Now().UnixNano())
	if err := sub.Subscribe(ctx, topic); err != nil {
		t.Fatal("subscribe: ", err)
	}
	payload := []byte("native MQTT payload")
	if err := pub.Publish(ctx, topic, payload, false); err != nil {
		t.Fatal("publish: ", err)
	}
	gotTopic, gotPayload, err := sub.Receive(ctx)
	if err != nil || gotTopic != topic || string(gotPayload) != string(payload) {
		t.Fatalf("receive: %q %q %v", gotTopic, gotPayload, err)
	}

	qosTopic := fmt.Sprintf("nyadb/qos/%d", time.Now().UnixNano())
	if err := sub.SubscribeWithOptions(ctx, qosTopic, SubscribeOptions{QoS: QoSExactlyOnce}); err != nil {
		t.Fatal("qos2 subscribe: ", err)
	}
	if err := pub.PublishQoS(ctx, qosTopic, []byte("exactly once"), QoSExactlyOnce, false); err != nil {
		t.Fatal("qos2 publish: ", err)
	}
	message, err := sub.ReceiveMessage(ctx)
	if err != nil || message.Topic != qosTopic || string(message.Payload) != "exactly once" || message.QoS != QoSExactlyOnce {
		t.Fatalf("qos2 receive: %#v %v", message, err)
	}
	if err := sub.Unsubscribe(ctx, topic); err != nil {
		t.Fatal("unsubscribe: ", err)
	}
}
