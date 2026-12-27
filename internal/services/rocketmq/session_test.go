package rocketmq

import (
	"context"
	"github.com/nyakang/nyadb/internal/services/connections"
	"os"
	"testing"
	"time"
)

func TestRocketMQNativeRoundTrip(t *testing.T) {
	if os.Getenv("NYADB_ROCKETMQ_IT") != "1" {
		t.Skip("requires explicit disposable RocketMQ nameserver")
	}
	p, _ := connections.Defaults(connections.RocketMQ)
	p.ID = 1
	p.Name = "RocketMQ integration"
	p.Host = "127.0.0.1"
	p.Port = 9876
	p.RocketMQOptions.Topic = "nyadb-it-topic"
	p.RocketMQOptions.GroupID = "nyadb-it-group"
	s, err := OpenSession(context.Background(), p, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rs := s.(*Session)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := rs.DeclareQueue(ctx, p.RocketMQOptions.Topic); err != nil {
		t.Fatal(err)
	}
	body := []byte("rocketmq-native-roundtrip")
	if err := rs.Publish(ctx, "", p.RocketMQOptions.Topic, body); err != nil {
		t.Fatal(err)
	}
	queues, err := rs.Queues(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, q := range queues {
		if q.Name == p.RocketMQOptions.Topic {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("topic missing from nameserver metadata: %+v", queues)
	}
	m, err := rs.Receive(ctx, p.RocketMQOptions.Topic)
	if err != nil {
		t.Fatal(err)
	}
	if string(m.Body) != string(body) {
		t.Fatalf("body=%q", m.Body)
	}
}
