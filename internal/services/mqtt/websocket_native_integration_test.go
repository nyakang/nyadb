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

func TestNativeMQTTWebSocketPublishSubscribeFixture(t *testing.T) {
	if os.Getenv("NYADB_MQTT_WS_IT") != "1" {
		t.Skip("requires explicit disposable MQTT WebSocket broker")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_MQTT_WS_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_MQTT_WS_PORT required")
	}
	p, _ := connections.Defaults(connections.MQTT)
	p.ID = 906
	p.Name = "MQTT WebSocket fixture"
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
	p.MQTTOptions.Transport = "websocket"
	p.MQTTOptions.WebSocketPath = "/mqtt"
	p.MQTTOptions.ClientID = fmt.Sprintf("nyadb-ws-sub-%d", time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	subRaw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal("websocket subscribe connection: ", err)
	}
	sub := subRaw.(*Session)
	defer sub.Close()
	p.ID++
	p.MQTTOptions.ClientID = fmt.Sprintf("nyadb-ws-pub-%d", time.Now().UnixNano())
	pubRaw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal("websocket publish connection: ", err)
	}
	pub := pubRaw.(*Session)
	defer pub.Close()
	topic := fmt.Sprintf("nyadb/ws/%d", time.Now().UnixNano())
	if err := sub.SubscribeWithOptions(ctx, topic, SubscribeOptions{QoS: QoSAtLeastOnce}); err != nil {
		t.Fatal("websocket subscribe: ", err)
	}
	if err := pub.PublishQoS(ctx, topic, []byte("websocket payload"), QoSAtLeastOnce, false); err != nil {
		t.Fatal("websocket publish: ", err)
	}
	message, err := sub.ReceiveMessage(ctx)
	if err != nil || message.Topic != topic || string(message.Payload) != "websocket payload" || message.QoS != QoSAtLeastOnce {
		t.Fatalf("websocket receive: %#v %v", message, err)
	}
}
