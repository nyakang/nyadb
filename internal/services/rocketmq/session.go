// Package rocketmq provides a native Apache RocketMQ nameserver and message console.
package rocketmq

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"sync"
	"time"

	rmq "github.com/apache/rocketmq-client-go/v2"
	"github.com/apache/rocketmq-client-go/v2/admin"
	"github.com/apache/rocketmq-client-go/v2/consumer"
	"github.com/apache/rocketmq-client-go/v2/primitive"
	"github.com/apache/rocketmq-client-go/v2/producer"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

type Message struct {
	Body        []byte
	RoutingKey  string
	Exchange    string
	DeliveryTag uint64
	Redelivered bool
}
type Queue struct {
	Name      string
	Messages  int
	Consumers int
}
type Exchange struct {
	Name string
	Type string
}

type Session struct {
	mu         sync.Mutex
	id         int64
	nameserver string
	group      string
	producer   rmq.Producer
	admin      admin.Admin
	consumers  map[string]rmq.PullConsumer
	topics     map[string]struct{}
	closed     bool
}

func OpenSession(ctx context.Context, p connections.Profile, password string) (contract.Session, error) {
	if ctx == nil || p.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	p, err := connections.NormalizeProfile(p)
	if err != nil || p.Kind != connections.RocketMQ {
		return nil, connections.ErrInvalid
	}
	port := p.Port
	if port == 0 {
		port = p.RocketMQOptions.NameServerPort
	}
	addr := net.JoinHostPort(p.Host, fmt.Sprint(port))
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}
	pr, err := rmq.NewProducer(producer.WithNameServer(primitive.NamesrvAddr{addr}), producer.WithGroupName(p.RocketMQOptions.GroupID))
	if err != nil {
		return nil, safeError(err)
	}
	if err = pr.Start(); err != nil {
		return nil, safeError(err)
	}
	a, err := admin.NewAdmin(admin.WithResolver(primitive.NewPassthroughResolver([]string{addr})))
	if err != nil {
		_ = pr.Shutdown()
		return nil, safeError(err)
	}
	s := &Session{id: p.ID, nameserver: addr, group: p.RocketMQOptions.GroupID, producer: pr, admin: a, consumers: map[string]rmq.PullConsumer{}, topics: map[string]struct{}{}}
	if p.RocketMQOptions.Topic != "" {
		s.topics[p.RocketMQOptions.Topic] = struct{}{}
	}
	return s, nil
}
func (s *Session) ProfileID() int64   { return s.id }
func (s *Session) Generation() uint64 { return 0 }
func (s *Session) Capabilities() contract.Capabilities {
	return contract.Capabilities{Metadata: true, Objects: true, Documents: true, Export: true}
}
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	pr := s.producer
	a := s.admin
	cs := make([]rmq.PullConsumer, 0, len(s.consumers))
	for _, c := range s.consumers {
		cs = append(cs, c)
	}
	s.consumers = nil
	s.mu.Unlock()
	var err error
	for _, c := range cs {
		err = errors.Join(err, c.Shutdown())
	}
	if pr != nil {
		err = errors.Join(err, pr.Shutdown())
	}
	if a != nil {
		err = errors.Join(err, a.Close())
	}
	return err
}
func (s *Session) Queues(ctx context.Context) ([]Queue, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, contract.ErrRevoked
	}
	a := s.admin
	fallback := make(map[string]struct{}, len(s.topics))
	for n := range s.topics {
		fallback[n] = struct{}{}
	}
	s.mu.Unlock()
	if a != nil {
		if list, err := a.FetchAllTopicList(ctx); err == nil {
			for _, n := range list.TopicList {
				fallback[n] = struct{}{}
			}
		}
	}
	out := make([]Queue, 0, len(fallback))
	for n := range fallback {
		out = append(out, Queue{Name: n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
func (s *Session) Exchanges(ctx context.Context) ([]Exchange, error) {
	q, e := s.Queues(ctx)
	if e != nil {
		return nil, e
	}
	out := make([]Exchange, len(q))
	for i := range q {
		out[i] = Exchange{Name: q[i].Name, Type: "topic"}
	}
	return out, nil
}
func (s *Session) DeclareQueue(ctx context.Context, name string) error {
	if name == "" || len(name) > 255 {
		return errors.New("invalid RocketMQ topic")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return contract.ErrRevoked
	}
	s.topics[name] = struct{}{}
	return nil
}
func (s *Session) Publish(ctx context.Context, exchange, key string, body []byte) error {
	if key == "" || len(body) > 16<<20 {
		return errors.New("invalid RocketMQ message")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return contract.ErrRevoked
	}
	pr := s.producer
	s.topics[key] = struct{}{}
	s.mu.Unlock()
	msg := primitive.NewMessage(key, append([]byte(nil), body...))
	_, err := pr.SendSync(ctx, msg)
	return safeError(err)
}
func (s *Session) Receive(ctx context.Context, topic string) (Message, error) {
	if topic == "" {
		return Message{}, errors.New("topic is required")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return Message{}, contract.ErrRevoked
	}
	c := s.consumers[topic]
	if c == nil {
		var err error
		c, err = rmq.NewPullConsumer(consumer.WithNameServer(primitive.NamesrvAddr{s.nameserver}), consumer.WithGroupName(s.group))
		if err != nil {
			s.mu.Unlock()
			return Message{}, safeError(err)
		}
		if err = c.Subscribe(topic, consumer.MessageSelector{Type: consumer.TAG, Expression: "*"}); err != nil {
			s.mu.Unlock()
			return Message{}, safeError(err)
		}
		if err = c.Start(); err != nil {
			s.mu.Unlock()
			return Message{}, safeError(err)
		}
		s.consumers[topic] = c
	}
	s.mu.Unlock()
	cr, err := c.Poll(ctx, 5*time.Second)
	if err != nil {
		return Message{}, safeError(err)
	}
	msgs := cr.GetMsgList()
	if len(msgs) == 0 {
		return Message{}, errors.New("no message")
	}
	m := msgs[0]
	c.ACK(ctx, cr, consumer.ConsumeSuccess)
	return Message{Body: append([]byte(nil), m.Body...), RoutingKey: topic, Exchange: topic, DeliveryTag: uint64(m.QueueOffset)}, nil
}
func safeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, contract.ErrRevoked) {
		return err
	}
	return fmt.Errorf("RocketMQ connection failed")
}

var _ contract.Session = (*Session)(nil)
