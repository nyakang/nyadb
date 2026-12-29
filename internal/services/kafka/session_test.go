package kafka

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestKafkaNativeTopicAndRoundTrip(t *testing.T) {
	if os.Getenv("NYADB_KAFKA_IT") != "1" {
		t.Skip("requires explicit disposable Kafka broker")
	}
	p, err := connections.Defaults(connections.Kafka)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port = 42, "Kafka IT", "127.0.0.1", 9092
	p.KafkaOptions.Topic, p.KafkaOptions.GroupID = "nyadb-kafka-it", "nyadb-it-unique"
	raw, err := OpenSession(context.Background(), p, "")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	s := raw.(*Session)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.DeclareQueue(ctx, p.KafkaOptions.Topic); err != nil {
		t.Fatal(err)
	}
	if err := s.IncreasePartitions(ctx, p.KafkaOptions.Topic, 2); err != nil {
		t.Fatal(err)
	}
	parts, err := s.conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := parts.ReadPartitions(p.KafkaOptions.Topic)
	_ = parts.Close()
	if err != nil || len(metadata) != 2 {
		t.Fatalf("Kafka partitions=%d err=%v", len(metadata), err)
	}
	if err := s.Publish(ctx, "", p.KafkaOptions.Topic, []byte("hello kafka")); err != nil {
		t.Fatal(err)
	}
	msg, err := s.Receive(ctx, p.KafkaOptions.Topic)
	if err != nil {
		t.Fatal(err)
	}
	if string(msg.Body) != "hello kafka" || msg.RoutingKey != p.KafkaOptions.Topic {
		t.Fatalf("unexpected message %+v", msg)
	}
	groups, err := s.Subscriptions(ctx, p.KafkaOptions.Topic)
	if err != nil {
		t.Fatal(err)
	}
	groupFound := false
	for _, group := range groups {
		if group.Name == p.KafkaOptions.GroupID {
			groupFound = true
			break
		}
	}
	if !groupFound {
		t.Fatalf("consumer group missing: %+v", groups)
	}
	if err := s.DeleteSubscription(ctx, p.KafkaOptions.Topic, p.KafkaOptions.GroupID); err != nil {
		t.Fatal(err)
	}
	queues, err := s.Queues(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, q := range queues {
		if q.Name == p.KafkaOptions.Topic {
			found = true
		}
	}
	if !found {
		t.Fatalf("topic missing: %+v", queues)
	}
	if err := s.DeleteQueue(ctx, p.KafkaOptions.Topic); err != nil {
		t.Fatal(err)
	}
	queues, err = s.Queues(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range queues {
		if q.Name == p.KafkaOptions.Topic {
			t.Fatalf("deleted topic still listed: %+v", queues)
		}
	}
}
