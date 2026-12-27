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
	if err := sub.SaveTopic(ctx, connections.MQTTTopic{Topic: topic, Alias: "round trip", QoS: 0, Enabled: true}); err != nil {
		t.Fatal("save topic: ", err)
	}
	payload := []byte("native MQTT payload")
	if err := pub.Publish(ctx, topic, payload, false); err != nil {
		t.Fatal("publish: ", err)
	}
	gotTopic, gotPayload, err := sub.Receive(ctx)
	if err != nil || gotTopic != topic || string(gotPayload) != string(payload) {
		t.Fatalf("receive: %q %q %v", gotTopic, gotPayload, err)
	}
	if topics := sub.Topics(); len(topics) != 1 || topics[0].Alias != "round trip" {
		t.Fatalf("saved topics: %+v", topics)
	}
	if history := pub.Messages(topic, 10); len(history) != 1 || !history[0].Sent || string(history[0].Payload) != string(payload) {
		t.Fatalf("published history: %+v", history)
	}
	if history := sub.Messages(topic, 10); len(history) != 1 || history[0].Sent || string(history[0].Payload) != string(payload) {
		t.Fatalf("received history: %+v", history)
	}
	_ = sub.Close()
	p.ID++
	p.MQTTOptions.ClientID = "nyadb-sub-recovered"
	p.MQTTOptions.SavedTopics = []connections.MQTTTopic{{Topic: topic, Alias: "round trip", Enabled: true}}
	recoveredRaw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal("saved topic recovery: ", err)
	}
	recovered := recoveredRaw.(*Session)
	defer recovered.Close()
	recoveredPayload := []byte("recovered MQTT payload")
	if err := pub.Publish(ctx, topic, recoveredPayload, false); err != nil {
		t.Fatal("recovered publish: ", err)
	}
	if _, got, err := recovered.Receive(ctx); err != nil || string(got) != string(recoveredPayload) {
		t.Fatalf("recovered receive: %q %v", got, err)
	}
	if err := recovered.DeleteTopic(ctx, topic); err != nil {
		t.Fatal("delete recovered topic: ", err)
	}

	qosTopic := fmt.Sprintf("nyadb/qos/%d", time.Now().UnixNano())
	if err := recovered.SubscribeWithOptions(ctx, qosTopic, SubscribeOptions{QoS: QoSExactlyOnce}); err != nil {
		t.Fatal("qos2 subscribe: ", err)
	}
	if err := pub.PublishQoS(ctx, qosTopic, []byte("exactly once"), QoSExactlyOnce, false); err != nil {
		t.Fatal("qos2 publish: ", err)
	}
	message, err := recovered.ReceiveMessage(ctx)
	if err != nil || message.Topic != qosTopic || string(message.Payload) != "exactly once" || message.QoS != QoSExactlyOnce {
		t.Fatalf("qos2 receive: %#v %v", message, err)
	}
}
