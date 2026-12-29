package rabbitmq

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestRabbitMQNativeRoundTripAndManagement(t *testing.T) {
	if os.Getenv("NYADB_RABBITMQ_IT") != "1" {
		t.Skip("requires explicit disposable RabbitMQ broker")
	}
	p, err := connections.Defaults(connections.RabbitMQ)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port, p.Username = 41, "RabbitMQ IT", "127.0.0.1", 5672, "nyadb"
	p.RabbitMQOptions.Queue, p.RabbitMQOptions.RoutingKey = "nyadb-it", "nyadb-it"
	s, err := OpenSession(context.Background(), p, "nyadb")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	x := s.(*Session)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := x.DeclareQueue(ctx, "nyadb-it"); err != nil {
		t.Fatal(err)
	}
	if err := x.Publish(ctx, "", "nyadb-it", []byte{0xff, 'o', 'k'}); err != nil {
		t.Fatal(err)
	}
	got, err := x.Receive(ctx, "nyadb-it")
	if err != nil {
		t.Fatal(err)
	}
	if got.RoutingKey != "nyadb-it" || string(got.Body) != string([]byte{0xff, 'o', 'k'}) {
		t.Fatalf("unexpected delivery %+v", got)
	}
	queues, err := x.Queues(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, q := range queues {
		if q.Name == "nyadb-it" {
			found = true
		}
	}
	if !found {
		t.Fatalf("management API omitted queue: %+v", queues)
	}
	if _, err := x.Exchanges(ctx); err != nil {
		t.Fatal(err)
	}
	purgeQueue := "nyadb-it-purge"
	if err := x.DeclareQueue(ctx, purgeQueue); err != nil {
		t.Fatal(err)
	}
	if err := x.Publish(ctx, "", purgeQueue, []byte("discard me")); err != nil {
		t.Fatal(err)
	}
	if err := x.PurgeQueue(ctx, purgeQueue); err != nil {
		t.Fatal(err)
	}
	queues, err = x.Queues(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range queues {
		if q.Name == purgeQueue && q.Messages != 0 {
			t.Fatalf("purged queue still has ready messages: %+v", q)
		}
	}
	if err := x.DeleteQueue(ctx, purgeQueue); err != nil {
		t.Fatal(err)
	}
	exchange := "nyadb-it-exchange"
	if err := x.DeclareExchange(ctx, exchange, "direct"); err != nil {
		t.Fatal(err)
	}
	exchanges, err := x.Exchanges(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundExchange := false
	for _, e := range exchanges {
		if e.Name == exchange {
			foundExchange = true
			break
		}
	}
	if !foundExchange {
		t.Fatalf("declared exchange missing from management API: %+v", exchanges)
	}
	bindingQueue := "nyadb-it-binding"
	if err := x.DeclareQueue(ctx, bindingQueue); err != nil {
		t.Fatal(err)
	}
	if err := x.BindQueue(ctx, bindingQueue, exchange, "route"); err != nil {
		t.Fatal(err)
	}
	bindings, err := x.Bindings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundBinding := false
	for _, b := range bindings {
		if b.Source == exchange && b.Destination == bindingQueue && b.RoutingKey == "route" {
			foundBinding = true
			break
		}
	}
	if !foundBinding {
		t.Fatalf("declared binding missing from management API: %+v", bindings)
	}
	if err := x.Publish(ctx, exchange, "route", []byte("bound message")); err != nil {
		t.Fatal(err)
	}
	bound, err := x.Receive(ctx, bindingQueue)
	if err != nil || string(bound.Body) != "bound message" {
		t.Fatalf("bound message=%+v err=%v", bound, err)
	}
	if err := x.UnbindQueue(ctx, bindingQueue, exchange, "route"); err != nil {
		t.Fatal(err)
	}
	bindings, err = x.Bindings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bindings {
		if b.Source == exchange && b.Destination == bindingQueue && b.RoutingKey == "route" {
			t.Fatalf("removed binding still present: %+v", bindings)
		}
	}
	if err := x.DeleteQueue(ctx, bindingQueue); err != nil {
		t.Fatal(err)
	}
	if err := x.DeleteExchange(ctx, exchange); err != nil {
		t.Fatal(err)
	}
	exchanges, err = x.Exchanges(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range exchanges {
		if e.Name == exchange {
			t.Fatalf("deleted exchange still present: %+v", exchanges)
		}
	}
	if err := x.DeleteQueue(ctx, "nyadb-it"); err != nil {
		t.Fatal(err)
	}
	queues, err = x.Queues(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range queues {
		if q.Name == "nyadb-it" {
			t.Fatalf("deleted queue still present: %+v", queues)
		}
	}
}
