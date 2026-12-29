// Package kafka provides the native Apache Kafka topic and message surface.
package kafka

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	kafkago "github.com/segmentio/kafka-go"
)

var ErrInvalid = errors.New("invalid Kafka connection")

type Message struct {
	Body        []byte
	RoutingKey  string
	Exchange    string
	DeliveryTag uint64
	Redelivered bool
}
type Queue struct {
	Name      string `json:"name"`
	Messages  int    `json:"messages"`
	Consumers int    `json:"consumers"`
}
type Exchange struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type Session struct {
	mu           sync.Mutex
	id           int64
	brokers      []string
	dialer       *kafkago.Dialer
	groupID      string
	defaultTopic string
	readers      map[string]*kafkago.Reader
	closed       bool
}

func OpenSession(ctx context.Context, p connections.Profile, password string) (contract.Session, error) {
	if ctx == nil || p.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	p, err := connections.NormalizeProfile(p)
	if err != nil || p.Kind != connections.Kafka {
		return nil, connections.ErrInvalid
	}
	o := p.KafkaOptions
	var tlsConfig *tls.Config
	if p.TLSMode != "disable" {
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: p.Host, InsecureSkipVerify: p.TLSMode == "require"} // #nosec G402 -- explicit profile setting.
	}
	dialer := &kafkago.Dialer{Timeout: time.Duration(o.ConnectTimeoutSeconds) * time.Second, DualStack: true, TLS: tlsConfig}
	address := net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port)))
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, safeError(err)
	}
	_ = conn.Close()
	return &Session{id: p.ID, brokers: []string{address}, dialer: dialer, groupID: o.GroupID, defaultTopic: o.Topic, readers: make(map[string]*kafkago.Reader)}, nil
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
	readers := make([]*kafkago.Reader, 0, len(s.readers))
	for _, r := range s.readers {
		readers = append(readers, r)
	}
	s.readers = nil
	s.mu.Unlock()
	var err error
	for _, r := range readers {
		err = errors.Join(err, r.Close())
	}
	return err
}

func (s *Session) conn(ctx context.Context) (*kafkago.Conn, error) {
	s.mu.Lock()
	closed, dialer := s.closed, s.dialer
	s.mu.Unlock()
	if closed {
		return nil, contract.ErrRevoked
	}
	return dialer.DialContext(ctx, "tcp", s.brokers[0])
}

func (s *Session) Queues(ctx context.Context) ([]Queue, error) {
	c, err := s.conn(ctx)
	if err != nil {
		return nil, safeError(err)
	}
	defer c.Close()
	parts, err := c.ReadPartitions()
	if err != nil {
		return nil, safeError(err)
	}
	seen := map[string]bool{}
	out := make([]Queue, 0)
	for _, p := range parts {
		if !seen[p.Topic] {
			seen[p.Topic] = true
			out = append(out, Queue{Name: p.Topic})
		}
	}
	return out, nil
}
func (s *Session) Exchanges(ctx context.Context) ([]Exchange, error) {
	queues, err := s.Queues(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Exchange, len(queues))
	for i, q := range queues {
		out[i] = Exchange{Name: q.Name, Type: "topic"}
	}
	return out, nil
}
func (s *Session) DeclareQueue(ctx context.Context, name string) error {
	if name == "" || strings.ContainsAny(name, "\x00\r\n") {
		return ErrInvalid
	}
	c, err := s.conn(ctx)
	if err != nil {
		return safeError(err)
	}
	defer c.Close()
	err = c.CreateTopics(kafkago.TopicConfig{Topic: name, NumPartitions: 1, ReplicationFactor: 1})
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "already exists") {
		return safeError(err)
	}
	return nil
}

// DeleteQueue removes a Kafka topic and its retained records. The operation is
// explicit because Kafka topic deletion is irreversible once the broker
// completes it.
func (s *Session) DeleteQueue(ctx context.Context, name string) error {
	if name == "" || strings.ContainsAny(name, "\x00\r\n") {
		return ErrInvalid
	}
	c, err := s.conn(ctx)
	if err != nil {
		return safeError(err)
	}
	defer c.Close()
	if err := c.DeleteTopics(name); err != nil && !strings.Contains(strings.ToLower(err.Error()), "unknown topic") {
		return safeError(err)
	}
	s.mu.Lock()
	if r := s.readers[name]; r != nil {
		_ = r.Close()
		delete(s.readers, name)
	}
	s.mu.Unlock()
	return nil
}
func (s *Session) Publish(ctx context.Context, exchange, routingKey string, body []byte) error {
	if routingKey == "" || len(body) > 16<<20 {
		return ErrInvalid
	}
	w := &kafkago.Writer{Addr: kafkago.TCP(s.brokers...), Topic: routingKey, Balancer: &kafkago.LeastBytes{}, RequiredAcks: kafkago.RequireAll}
	defer w.Close()
	if err := w.WriteMessages(ctx, kafkago.Message{Value: append([]byte(nil), body...)}); err != nil {
		return safeError(err)
	}
	return nil
}
func (s *Session) Receive(ctx context.Context, topic string) (Message, error) {
	if topic == "" {
		return Message{}, ErrInvalid
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return Message{}, contract.ErrRevoked
	}
	r := s.readers[topic]
	if r == nil {
		r = kafkago.NewReader(kafkago.ReaderConfig{Brokers: s.brokers, Topic: topic, GroupID: "", MinBytes: 1, MaxBytes: 16 << 20, MaxWait: 250 * time.Millisecond, StartOffset: kafkago.FirstOffset})
		s.readers[topic] = r
	}
	s.mu.Unlock()
	m, err := r.ReadMessage(ctx)
	if err != nil {
		return Message{}, safeError(err)
	}
	return Message{Body: append([]byte(nil), m.Value...), RoutingKey: m.Topic, DeliveryTag: uint64(m.Offset)}, nil
}
func safeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, contract.ErrRevoked) {
		return err
	}
	return fmt.Errorf("Kafka connection failed")
}

var _ contract.Session = (*Session)(nil)
