// Package rabbitmq provides the native RabbitMQ AMQP and management surface.
// It keeps queue operations behind a neutral session used by the MQ workspace.
package rabbitmq

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	amqp "github.com/rabbitmq/amqp091-go"
)

var (
	ErrInvalid  = errors.New("invalid RabbitMQ connection")
	ErrProtocol = errors.New("invalid RabbitMQ response")
)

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

type Binding struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	RoutingKey  string `json:"routing_key"`
}

type Session struct {
	mu          sync.Mutex
	id          int64
	conn        *amqp.Connection
	channel     *amqp.Channel
	host        string
	mgmtPort    uint16
	vhost       string
	user        string
	password    string
	tlsMode     string
	tlsConfig   *tls.Config
	deliveries  map[string]<-chan amqp.Delivery
	consumerSeq uint64
	closed      bool
}

func OpenSession(ctx context.Context, p connections.Profile, password string) (contract.Session, error) {
	if ctx == nil || p.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	p, err := connections.NormalizeProfile(p)
	if err != nil || p.Kind != connections.RabbitMQ {
		return nil, connections.ErrInvalid
	}
	o := p.RabbitMQOptions
	vhost := o.VHost
	if vhost == "" {
		vhost = "/"
	}
	scheme := "amqp"
	if p.TLSMode != "disable" {
		scheme = "amqps"
	}
	u := url.URL{Scheme: scheme, Host: net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))), Path: vhost}
	u.User = url.UserPassword(p.Username, password)
	dialer := &net.Dialer{Timeout: time.Duration(o.ConnectTimeoutSeconds) * time.Second}
	cfg := amqp.Config{Properties: amqp.Table{"connection_name": "NyaDB"}, Vhost: vhost, Locale: "en_US", Dial: func(network, address string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, address)
	}}
	if p.TLSMode != "disable" {
		tlsConfig, tlsErr := rabbitMQTLSConfig(p)
		if tlsErr != nil {
			return nil, tlsErr
		}
		cfg.TLSClientConfig = tlsConfig
	}
	conn, err := amqp.DialConfig(u.String(), cfg)
	if err != nil {
		return nil, safeError(err)
	}
	ch, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		return nil, safeError(err)
	}
	return &Session{id: p.ID, conn: conn, channel: ch, host: p.Host, mgmtPort: o.ManagementPort, vhost: vhost, user: p.Username, password: password, tlsMode: p.TLSMode, tlsConfig: cfg.TLSClientConfig, deliveries: make(map[string]<-chan amqp.Delivery)}, nil
}

func rabbitMQTLSConfig(p connections.Profile) (*tls.Config, error) {
	o := p.RabbitMQOptions
	serverName := o.ServerName
	if serverName == "" {
		serverName = p.Host
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: serverName, InsecureSkipVerify: o.InsecureSkipVerify} // #nosec G402 -- explicit profile setting.
	if o.CAFile != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		pem, err := os.ReadFile(o.CAFile)
		if err != nil {
			return nil, fmt.Errorf("read RabbitMQ TLS CA file: %w", err)
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, connections.ErrInvalid
		}
		cfg.RootCAs = pool
	}
	if o.ClientCertFile != "" {
		cert, err := tls.LoadX509KeyPair(o.ClientCertFile, o.ClientKeyFile)
		if err != nil {
			return nil, fmt.Errorf("load RabbitMQ TLS client certificate/key: %w", err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return cfg, nil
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
	ch, conn := s.channel, s.conn
	s.channel, s.conn = nil, nil
	s.mu.Unlock()
	var err error
	if ch != nil {
		err = ch.Close()
	}
	if conn != nil {
		err = errors.Join(err, conn.Close())
	}
	return err
}

func (s *Session) DeclareQueue(ctx context.Context, name string) error {
	if name == "" || strings.ContainsAny(name, "\x00\r\n") {
		return ErrInvalid
	}
	s.mu.Lock()
	ch := s.channel
	closed := s.closed
	s.mu.Unlock()
	if closed || ch == nil {
		return contract.ErrRevoked
	}
	_, err := ch.QueueDeclare(name, true, false, false, false, nil)
	return safeError(err)
}

// DeleteQueue removes a queue through the broker channel. The operation is
// intentionally explicit and uses RabbitMQ's safe defaults, so queues with
// active consumers or pending messages are not silently discarded.
func (s *Session) DeleteQueue(ctx context.Context, name string) error {
	if name == "" || strings.ContainsAny(name, "\x00\r\n") {
		return ErrInvalid
	}
	s.mu.Lock()
	ch := s.channel
	closed := s.closed
	s.mu.Unlock()
	if closed || ch == nil {
		return contract.ErrRevoked
	}
	_, err := ch.QueueDelete(name, false, false, false)
	return safeError(err)
}

// PurgeQueue removes ready messages while retaining the queue declaration.
func (s *Session) PurgeQueue(ctx context.Context, name string) error {
	if name == "" || strings.ContainsAny(name, "\x00\r\n") {
		return ErrInvalid
	}
	s.mu.Lock()
	ch := s.channel
	closed := s.closed
	s.mu.Unlock()
	if closed || ch == nil {
		return contract.ErrRevoked
	}
	_, err := ch.QueuePurge(name, false)
	return safeError(err)
}

// DeclareExchange creates a durable exchange for message routing.
func (s *Session) DeclareExchange(ctx context.Context, name, kind string) error {
	if name == "" || strings.ContainsAny(name, "\x00\r\n") || kind == "" || strings.ContainsAny(kind, "\x00\r\n") {
		return ErrInvalid
	}
	s.mu.Lock()
	ch := s.channel
	closed := s.closed
	s.mu.Unlock()
	if closed || ch == nil {
		return contract.ErrRevoked
	}
	err := ch.ExchangeDeclare(name, kind, true, false, false, false, nil)
	return safeError(err)
}

// DeleteExchange removes an exchange while retaining queues and consumers.
func (s *Session) DeleteExchange(ctx context.Context, name string) error {
	if name == "" || strings.ContainsAny(name, "\x00\r\n") {
		return ErrInvalid
	}
	s.mu.Lock()
	ch := s.channel
	closed := s.closed
	s.mu.Unlock()
	if closed || ch == nil {
		return contract.ErrRevoked
	}
	err := ch.ExchangeDelete(name, false, false)
	return safeError(err)
}

// BindQueue attaches a queue to an exchange with the supplied routing key.
func (s *Session) BindQueue(ctx context.Context, queue, exchange, routingKey string) error {
	if queue == "" || exchange == "" || strings.ContainsAny(queue, "\x00\r\n") || strings.ContainsAny(exchange, "\x00\r\n") || strings.ContainsAny(routingKey, "\x00\r\n") {
		return ErrInvalid
	}
	s.mu.Lock()
	ch := s.channel
	closed := s.closed
	s.mu.Unlock()
	if closed || ch == nil {
		return contract.ErrRevoked
	}
	err := ch.QueueBind(queue, routingKey, exchange, false, nil)
	return safeError(err)
}

// UnbindQueue removes a queue binding from an exchange.
func (s *Session) UnbindQueue(ctx context.Context, queue, exchange, routingKey string) error {
	if queue == "" || exchange == "" || strings.ContainsAny(queue, "\x00\r\n") || strings.ContainsAny(exchange, "\x00\r\n") || strings.ContainsAny(routingKey, "\x00\r\n") {
		return ErrInvalid
	}
	s.mu.Lock()
	ch := s.channel
	closed := s.closed
	s.mu.Unlock()
	if closed || ch == nil {
		return contract.ErrRevoked
	}
	err := ch.QueueUnbind(queue, routingKey, exchange, nil)
	return safeError(err)
}

func (s *Session) Publish(ctx context.Context, exchange, routingKey string, body []byte) error {
	if routingKey == "" || len(body) > 16<<20 {
		return ErrInvalid
	}
	s.mu.Lock()
	ch := s.channel
	closed := s.closed
	s.mu.Unlock()
	if closed || ch == nil {
		return contract.ErrRevoked
	}
	if err := ch.PublishWithContext(ctx, exchange, routingKey, false, false, amqp.Publishing{ContentType: "application/octet-stream", Body: append([]byte(nil), body...), Timestamp: time.Now().UTC()}); err != nil {
		return safeError(err)
	}
	return nil
}

func (s *Session) Receive(ctx context.Context, queue string) (Message, error) {
	if queue == "" {
		return Message{}, ErrInvalid
	}
	s.mu.Lock()
	deliveries := s.deliveries[queue]
	ch := s.channel
	closed := s.closed
	if deliveries == nil && !closed && ch != nil {
		var err error
		consumerTag := "nyadb-" + strconv.FormatUint(atomic.AddUint64(&s.consumerSeq, 1), 10)
		deliveries, err = ch.Consume(queue, consumerTag, true, false, false, false, nil)
		if err == nil {
			s.deliveries[queue] = deliveries
		}
		if err != nil {
			s.mu.Unlock()
			return Message{}, safeError(err)
		}
	}
	s.mu.Unlock()
	if closed || deliveries == nil {
		return Message{}, contract.ErrRevoked
	}
	select {
	case <-ctx.Done():
		return Message{}, ctx.Err()
	case delivery, ok := <-deliveries:
		if !ok {
			return Message{}, contract.ErrRevoked
		}
		return Message{Body: append([]byte(nil), delivery.Body...), RoutingKey: delivery.RoutingKey, Exchange: delivery.Exchange, DeliveryTag: delivery.DeliveryTag, Redelivered: delivery.Redelivered}, nil
	}
}

func (s *Session) Queues(ctx context.Context) ([]Queue, error) {
	var out []Queue
	if err := s.management(ctx, "/api/queues/"+url.PathEscape(s.vhost), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Session) Exchanges(ctx context.Context) ([]Exchange, error) {
	var out []Exchange
	if err := s.management(ctx, "/api/exchanges/"+url.PathEscape(s.vhost), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Session) Bindings(ctx context.Context) ([]Binding, error) {
	var out []Binding
	if err := s.management(ctx, "/api/bindings/"+url.PathEscape(s.vhost), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Session) management(ctx context.Context, path string, target any) error {
	scheme := "http"
	if s.tlsMode != "disable" {
		scheme = "https"
	}
	u := fmt.Sprintf("%s://%s:%d%s", scheme, s.host, s.mgmtPort, path)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(s.user, s.password)
	client := &http.Client{Timeout: 15 * time.Second}
	if s.tlsMode != "disable" {
		cfg := s.tlsConfig
		if cfg != nil {
			cfg = cfg.Clone()
		}
		client.Transport = &http.Transport{TLSClientConfig: cfg}
	}
	resp, err := client.Do(req)
	if err != nil {
		return safeError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("RabbitMQ management returned HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(target); err != nil {
		return ErrProtocol
	}
	return nil
}

func safeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, contract.ErrRevoked) {
		return err
	}
	return errors.New("RabbitMQ connection failed")
}

var _ contract.Session = (*Session)(nil)
