package kafka

import (
	"context"
	"os"
	"strconv"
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
	if err := s.SetTopicPolicy(ctx, p.KafkaOptions.Topic, 60000, "delete"); err != nil {
		t.Fatal("set topic policy: ", err)
	}
	policy, err := s.TopicPolicy(ctx, p.KafkaOptions.Topic)
	if err != nil || policy.RetentionMillis != 60000 || policy.CleanupPolicy != "delete" {
		t.Fatalf("topic policy=%+v err=%v", policy, err)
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
	if err := s.ResetSubscriptionEarliest(ctx, p.KafkaOptions.Topic, p.KafkaOptions.GroupID); err != nil {
		t.Fatal("reset subscription earliest: ", err)
	}
	if err := s.SkipSubscriptionBacklog(ctx, p.KafkaOptions.Topic, p.KafkaOptions.GroupID); err != nil {
		t.Fatal("skip subscription backlog: ", err)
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

func TestKafkaSubscriptionBacklogReal(t *testing.T) {
	if os.Getenv("NYADB_KAFKA_IT") != "1" {
		t.Skip("requires explicit disposable Kafka broker")
	}
	p, err := connections.Defaults(connections.Kafka)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port = 43, "Kafka backlog IT", "127.0.0.1", 9092
	p.KafkaOptions.Topic, p.KafkaOptions.GroupID = "nyadb-kafka-backlog-it", "nyadb-backlog-unique"
	raw, err := OpenSession(context.Background(), p, "")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	s := raw.(*Session)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := s.DeclareQueue(ctx, p.KafkaOptions.Topic); err != nil {
		t.Fatal(err)
	}
	otherTopic := p.KafkaOptions.Topic + "-other"
	if err := s.DeclareQueue(ctx, otherTopic); err != nil {
		t.Fatal(err)
	}
	defer s.DeleteQueue(context.Background(), p.KafkaOptions.Topic)
	defer s.DeleteQueue(context.Background(), otherTopic)
	for i := 0; i < 4; i++ {
		var publishErr error
		for attempt := 0; attempt < 20; attempt++ {
			publishErr = s.Publish(ctx, "", p.KafkaOptions.Topic, []byte("backlog"))
			if publishErr == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if publishErr != nil {
			t.Fatal(publishErr)
		}
	}
	if _, err := s.Receive(ctx, p.KafkaOptions.Topic); err != nil {
		t.Fatal(err)
	}
	var got *Subscription
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		groups, listErr := s.Subscriptions(ctx, p.KafkaOptions.Topic)
		if listErr != nil {
			t.Fatal(listErr)
		}
		for i := range groups {
			if groups[i].Name == p.KafkaOptions.GroupID {
				got = &groups[i]
				break
			}
		}
		if got != nil {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if got == nil {
		t.Fatal("consumer group missing from topic subscription snapshot")
	}
	if !got.BacklogAvailable || got.Backlog < 1 {
		t.Fatalf("expected known positive backlog after one of four messages was consumed, got %+v", *got)
	}
	otherGroups, err := s.Subscriptions(ctx, otherTopic)
	if err != nil {
		t.Fatal(err)
	}
	for _, group := range otherGroups {
		if group.Name == p.KafkaOptions.GroupID {
			t.Fatalf("group for %s leaked into unrelated topic %s: %+v", p.KafkaOptions.Topic, otherTopic, otherGroups)
		}
	}
}

func TestKafkaNativeTLSCertificateFixture(t *testing.T) {
	if os.Getenv("NYADB_KAFKA_TLS_IT") != "1" {
		t.Skip("requires explicit Kafka TLS proxy fixture")
	}
	p, err := connections.Defaults(connections.Kafka)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port = 43, "Kafka TLS IT", "127.0.0.1", 19092
	p.TLSMode = "verify-full"
	p.KafkaOptions.CAFile = os.Getenv("NYADB_KAFKA_CA_FILE")
	p.KafkaOptions.ClientCertFile = os.Getenv("NYADB_KAFKA_CLIENT_CERT_FILE")
	p.KafkaOptions.ClientKeyFile = os.Getenv("NYADB_KAFKA_CLIENT_KEY_FILE")
	p.KafkaOptions.ServerName = "localhost"
	p.KafkaOptions.Topic, p.KafkaOptions.GroupID = "nyadb-kafka-tls-it", "nyadb-kafka-tls-group"
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	raw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	s := raw.(*Session)
	defer s.Close()
	if err := s.DeclareQueue(ctx, p.KafkaOptions.Topic); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteQueue(ctx, p.KafkaOptions.Topic); err != nil {
		t.Fatal(err)
	}
	p.KafkaOptions.ClientCertFile = ""
	p.KafkaOptions.ClientKeyFile = ""
	bad, err := OpenSession(ctx, p, "")
	if err == nil {
		badSession := bad.(*Session)
		defer badSession.Close()
		if _, callErr := badSession.Queues(ctx); callErr == nil {
			t.Fatal("Kafka TLS proxy accepted a connection without a client certificate")
		}
	}
}

func TestKafkaNativeSASLFixture(t *testing.T) {
	if os.Getenv("NYADB_KAFKA_SASL_IT") != "1" {
		t.Skip("requires explicit Kafka SASL fixture")
	}
	p, err := connections.Defaults(connections.Kafka)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port, p.Username = 44, "Kafka SASL IT", "127.0.0.1", 19093, "admin"
	p.KafkaOptions.SASLMechanism = "plain"
	p.KafkaOptions.Topic, p.KafkaOptions.GroupID = "nyadb-kafka-sasl-it", "nyadb-kafka-sasl-group"
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	raw, err := OpenSession(ctx, p, "secret")
	if err != nil {
		t.Fatal(err)
	}
	s := raw.(*Session)
	defer s.Close()
	if err := s.DeclareQueue(ctx, p.KafkaOptions.Topic); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteQueue(ctx, p.KafkaOptions.Topic); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSession(ctx, p, "wrong"); err == nil {
		t.Fatal("Kafka SASL fixture accepted invalid credentials")
	}
}

func TestKafkaNativeSASLOverTLSFixture(t *testing.T) {
	if os.Getenv("NYADB_KAFKA_SASL_TLS_IT") != "1" {
		t.Skip("requires explicit Kafka SASL over TLS fixture")
	}
	p, err := connections.Defaults(connections.Kafka)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port, p.Username = 45, "Kafka SASL TLS IT", "127.0.0.1", 19193, "admin"
	if port := os.Getenv("NYADB_KAFKA_SASL_TLS_PORT"); port != "" {
		parsedPort, parseErr := strconv.Atoi(port)
		if parseErr != nil || parsedPort < 1 || parsedPort > 65535 {
			t.Fatalf("invalid Kafka SASL TLS port %q", port)
		}
		p.Port = uint16(parsedPort)
	}
	p.TLSMode = "verify-full"
	p.KafkaOptions.CAFile = os.Getenv("NYADB_KAFKA_CA_FILE")
	p.KafkaOptions.ClientCertFile = os.Getenv("NYADB_KAFKA_CLIENT_CERT_FILE")
	p.KafkaOptions.ClientKeyFile = os.Getenv("NYADB_KAFKA_CLIENT_KEY_FILE")
	p.KafkaOptions.ServerName = "localhost"
	p.KafkaOptions.SASLMechanism = "plain"
	p.KafkaOptions.Topic, p.KafkaOptions.GroupID = "nyadb-kafka-sasl-tls-it", "nyadb-kafka-sasl-tls-group"
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	raw, err := OpenSession(ctx, p, "secret")
	if err != nil {
		t.Fatal(err)
	}
	s := raw.(*Session)
	defer s.Close()
	if err := s.DeclareQueue(ctx, p.KafkaOptions.Topic); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteQueue(ctx, p.KafkaOptions.Topic); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSession(ctx, p, "wrong"); err == nil {
		t.Fatal("Kafka SASL over TLS fixture accepted invalid credentials")
	}
}
