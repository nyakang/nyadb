package pulsar

import (
	"context"
	"github.com/nyakang/nyadb/internal/services/connections"
	"os"
	"strconv"
	"testing"
	"time"
)

func TestPulsarNativeTopicAndRoundTrip(t *testing.T) {
	if os.Getenv("NYADB_PULSAR_IT") != "1" {
		t.Skip("requires explicit disposable Pulsar broker")
	}
	p, _ := connections.Defaults(connections.Pulsar)
	p.ID = 1
	p.Name = "Pulsar integration"
	p.Host = "127.0.0.1"
	p.Port = 26650
	p.PulsarOptions.AdminPort = 28080
	p.PulsarOptions.Topic = "nyadb-it-topic-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	p.PulsarOptions.Partitions = 3
	p.PulsarOptions.Subscription = "nyadb-it-sub"
	s, err := OpenSession(context.Background(), p, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rs := s.(*Session)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := rs.DeclareQueue(ctx, p.PulsarOptions.Topic); err != nil {
		t.Fatal(err)
	}
	// Simulate a profile that did not carry the existing topic's partition
	// count. Reset and skip must discover the real count from Admin REST.
	rs.partitionCount = 1
	if err := rs.CreateSubscription(ctx, p.PulsarOptions.Topic, p.PulsarOptions.Subscription); err != nil {
		t.Fatal(err)
	}
	subs, err := rs.Subscriptions(ctx, p.PulsarOptions.Topic)
	if err != nil {
		t.Fatal(err)
	}
	foundSub := false
	for _, sub := range subs {
		if sub.Name == p.PulsarOptions.Subscription {
			foundSub = true
			break
		}
	}
	if !foundSub {
		t.Fatalf("subscription missing: %+v", subs)
	}
	body := []byte("pulsar-native-roundtrip")
	if err := rs.Publish(ctx, "", p.PulsarOptions.Topic, body); err != nil {
		t.Fatal(err)
	}
	m, err := rs.Receive(ctx, p.PulsarOptions.Topic)
	if err != nil {
		t.Fatal(err)
	}
	if string(m.Body) != string(body) {
		t.Fatalf("body=%q", m.Body)
	}
	if err := rs.ResetSubscriptionEarliest(ctx, p.PulsarOptions.Topic, p.PulsarOptions.Subscription); err != nil {
		t.Fatal(err)
	}
	if err := rs.SkipSubscriptionBacklog(ctx, p.PulsarOptions.Topic, p.PulsarOptions.Subscription); err != nil {
		t.Fatal(err)
	}
	secondSub := "nyadb-it-sub-2"
	if err := rs.CreateSubscription(ctx, p.PulsarOptions.Topic, secondSub); err != nil {
		t.Fatal(err)
	}
	if err := rs.SkipSubscriptionBacklog(ctx, p.PulsarOptions.Topic, secondSub); err != nil {
		t.Fatal(err)
	}
	secondBody := []byte("pulsar-subscription-switch")
	if err := rs.Publish(ctx, "", p.PulsarOptions.Topic, secondBody); err != nil {
		t.Fatal(err)
	}
	got, err := rs.Receive(ctx, p.PulsarOptions.Topic)
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Body) != string(secondBody) {
		t.Fatalf("switched subscription body=%q", got.Body)
	}
	if err := rs.DeleteSubscription(ctx, p.PulsarOptions.Topic, secondSub); err != nil {
		t.Fatal(err)
	}
	subs, err = rs.Subscriptions(ctx, p.PulsarOptions.Topic)
	if err != nil {
		t.Fatal(err)
	}
	for _, sub := range subs {
		if sub.Name == secondSub {
			t.Fatalf("deleted Pulsar subscription still listed: %+v", subs)
		}
	}
	if err := rs.DeleteQueue(ctx, p.PulsarOptions.Topic); err != nil {
		t.Fatal(err)
	}
	queues, err := rs.Queues(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, queue := range queues {
		if queue.Name == p.PulsarOptions.Topic {
			t.Fatalf("deleted Pulsar topic still listed: %+v", queues)
		}
	}
}

func TestPulsarNativeTLSCertificateFixture(t *testing.T) {
	if os.Getenv("NYADB_PULSAR_TLS_IT") != "1" {
		t.Skip("requires explicit Pulsar mTLS proxy fixture")
	}
	p, _ := connections.Defaults(connections.Pulsar)
	p.ID, p.Name, p.Host, p.Port = 2, "Pulsar TLS integration", "127.0.0.1", 26651
	p.TLSMode = "verify-full"
	p.PulsarOptions.AdminPort = 28081
	p.PulsarOptions.CAFile = os.Getenv("NYADB_PULSAR_CA_FILE")
	p.PulsarOptions.ClientCertFile = os.Getenv("NYADB_PULSAR_CLIENT_CERT_FILE")
	p.PulsarOptions.ClientKeyFile = os.Getenv("NYADB_PULSAR_CLIENT_KEY_FILE")
	p.PulsarOptions.ServerName = "localhost"
	p.PulsarOptions.Topic = "nyadb-tls-topic-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	raw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	s := raw.(*Session)
	defer s.Close()
	if err := s.DeclareQueue(ctx, p.PulsarOptions.Topic); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Queues(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteQueue(ctx, p.PulsarOptions.Topic); err != nil {
		t.Fatal(err)
	}
	p.PulsarOptions.ClientCertFile = ""
	p.PulsarOptions.ClientKeyFile = ""
	bad, err := OpenSession(ctx, p, "")
	if err == nil {
		badSession := bad.(*Session)
		defer badSession.Close()
		if _, callErr := badSession.Queues(ctx); callErr == nil {
			t.Fatal("Pulsar TLS proxy accepted a connection without a client certificate")
		}
	}
}
