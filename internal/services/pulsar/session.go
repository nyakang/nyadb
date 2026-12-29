// Package pulsar provides a native Apache Pulsar Admin REST and WebSocket session.
package pulsar

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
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
type Subscription struct{ Name string }

type Session struct {
	mu                              sync.Mutex
	id                              int64
	host                            string
	adminPort                       uint16
	tenant, namespace, subscription string
	token                           string
	partitionCount                  int
	http                            *http.Client
	ws                              *websocket.Dialer
	topics                          map[string]struct{}
	consumers                       map[string]*websocket.Conn
	closed                          bool
}

func OpenSession(ctx context.Context, p connections.Profile, password string) (contract.Session, error) {
	if ctx == nil || p.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	p, err := connections.NormalizeProfile(p)
	if err != nil || p.Kind != connections.Pulsar {
		return nil, connections.ErrInvalid
	}
	o := p.PulsarOptions
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: p.Host, InsecureSkipVerify: p.PulsarOptions.InsecureSkipVerify} // #nosec G402 -- explicit profile setting
	if p.PulsarOptions.ServerName != "" {
		tlsCfg.ServerName = p.PulsarOptions.ServerName
	}
	if p.PulsarOptions.CAFile != "" {
		pool, poolErr := x509.SystemCertPool()
		if poolErr != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		pem, readErr := os.ReadFile(p.PulsarOptions.CAFile)
		if readErr != nil {
			return nil, safeError(readErr)
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, connections.ErrInvalid
		}
		tlsCfg.RootCAs = pool
	}
	if p.PulsarOptions.ClientCertFile != "" {
		cert, certErr := tls.LoadX509KeyPair(p.PulsarOptions.ClientCertFile, p.PulsarOptions.ClientKeyFile)
		if certErr != nil {
			return nil, safeError(certErr)
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
	}
	client := &http.Client{Timeout: time.Duration(o.ConnectTimeoutSeconds) * time.Second, Transport: &http.Transport{TLSClientConfig: tlsCfg}}
	scheme := "http"
	if p.TLSMode != "disable" {
		scheme = "https"
	}
	base := fmt.Sprintf("%s://%s:%d", scheme, p.Host, o.AdminPort)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/admin/v2/brokers/version", nil)
	if err != nil {
		return nil, err
	}
	if password != "" {
		req.Header.Set("Authorization", "Bearer "+password)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, safeError(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Pulsar Admin returned HTTP %d", resp.StatusCode)
	}
	wsScheme := "ws"
	if p.TLSMode != "disable" {
		wsScheme = "wss"
	}
	return &Session{id: p.ID, host: wsScheme + "://" + p.Host, adminPort: o.AdminPort, tenant: o.Tenant, namespace: o.Namespace, subscription: o.Subscription, token: password, partitionCount: o.Partitions, http: client, ws: &websocket.Dialer{TLSClientConfig: tlsCfg, HandshakeTimeout: time.Duration(o.ConnectTimeoutSeconds) * time.Second}, topics: map[string]struct{}{}, consumers: map[string]*websocket.Conn{}}, nil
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
	cs := make([]*websocket.Conn, 0, len(s.consumers))
	for _, c := range s.consumers {
		cs = append(cs, c)
	}
	s.consumers = nil
	s.mu.Unlock()
	var err error
	for _, c := range cs {
		err = errors.Join(err, c.Close())
	}
	return err
}
func (s *Session) adminBase() string {
	scheme := "http"
	if strings.HasPrefix(s.host, "wss://") {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s:%d", scheme, strings.TrimPrefix(strings.TrimPrefix(s.host, "ws://"), "wss://"), s.adminPort)
}
func (s *Session) wsBase() string { return s.host + fmt.Sprintf(":%d", s.adminPort) }
func (s *Session) adminRequest(ctx context.Context, method, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.adminBase()+path, nil)
	if err != nil {
		return nil, err
	}
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	return s.http.Do(req)
}
func (s *Session) adminRequestJSON(ctx context.Context, method, path string, value any) (*http.Response, error) {
	body, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, s.adminBase()+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	return s.http.Do(req)
}
func (s *Session) topicPath(name string) string {
	return "/admin/v2/persistent/" + url.PathEscape(s.tenant) + "/" + url.PathEscape(s.namespace) + "/" + url.PathEscape(name)
}
func (s *Session) Queues(ctx context.Context) ([]Queue, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, contract.ErrRevoked
	}
	fallback := map[string]struct{}{}
	for n := range s.topics {
		fallback[n] = struct{}{}
	}
	s.mu.Unlock()
	resp, err := s.adminRequest(ctx, http.MethodGet, "/admin/v2/persistent/"+url.PathEscape(s.tenant)+"/"+url.PathEscape(s.namespace))
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode < 300 {
			var names []string
			if json.NewDecoder(resp.Body).Decode(&names) == nil {
				for _, full := range names {
					parts := strings.Split(full, "/")
					if len(parts) > 0 {
						fallback[parts[len(parts)-1]] = struct{}{}
					}
				}
			}
		}
	}
	if err != nil {
		return nil, safeError(err)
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
		out[i] = Exchange{Name: q[i].Name, Type: "persistent"}
	}
	return out, nil
}
func (s *Session) DeclareQueue(ctx context.Context, name string) error {
	if name == "" || strings.ContainsAny(name, "\x00\r\n/") {
		return errors.New("invalid Pulsar topic")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return contract.ErrRevoked
	}
	s.topics[name] = struct{}{}
	s.mu.Unlock()
	var resp *http.Response
	var err error
	if s.partitions() > 1 {
		resp, err = s.adminRequestJSON(ctx, http.MethodPut, s.topicPath(name)+"/partitions", s.partitions())
	} else {
		resp, err = s.adminRequest(ctx, http.MethodPut, s.topicPath(name))
	}
	if err != nil {
		return safeError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != 409 {
		return fmt.Errorf("Pulsar topic creation returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// DeleteQueue removes a persistent topic through the Pulsar Admin API. A
// missing topic is treated as an idempotent success so recovery cleanup can be
// retried safely.
func (s *Session) DeleteQueue(ctx context.Context, name string) error {
	if name == "" || strings.ContainsAny(name, "\x00\r\n/") {
		return errors.New("invalid Pulsar topic")
	}
	resp, err := s.adminRequest(ctx, http.MethodDelete, s.topicPath(name)+"?force=true")
	if err != nil {
		return safeError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("Pulsar topic deletion returned HTTP %d", resp.StatusCode)
	}
	s.mu.Lock()
	delete(s.topics, name)
	if conn := s.consumers[name]; conn != nil {
		_ = conn.Close()
		delete(s.consumers, name)
	}
	s.mu.Unlock()
	return nil
}
func (s *Session) partitions() int { return s.partitionCount }
func (s *Session) partitionCountForTopic(ctx context.Context, topic string) int {
	resp, err := s.adminRequest(ctx, http.MethodGet, s.topicPath(topic)+"/partitions")
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode < 300 {
			var out struct {
				Partitions int `json:"partitions"`
			}
			if json.NewDecoder(resp.Body).Decode(&out) == nil && out.Partitions > 1 {
				return out.Partitions
			}
		}
	}
	return s.partitions()
}
func (s *Session) subscriptionPath(topic, sub string) string {
	return s.topicPath(topic) + "/subscription/" + url.PathEscape(sub)
}
func (s *Session) Subscriptions(ctx context.Context, topic string) ([]Subscription, error) {
	if topic == "" {
		return nil, errors.New("topic is required")
	}
	resp, err := s.adminRequest(ctx, http.MethodGet, s.topicPath(topic)+"/subscriptions")
	if err != nil {
		return nil, safeError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Pulsar subscription listing returned HTTP %d", resp.StatusCode)
	}
	var names []string
	if err := json.NewDecoder(resp.Body).Decode(&names); err != nil {
		return nil, safeError(err)
	}
	out := make([]Subscription, 0, len(names))
	for _, name := range names {
		out = append(out, Subscription{Name: name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
func (s *Session) CreateSubscription(ctx context.Context, topic, sub string) error {
	if topic == "" || sub == "" || strings.ContainsAny(sub, "\x00\r\n/") {
		return errors.New("invalid Pulsar subscription")
	}
	resp, err := s.adminRequestJSON(ctx, http.MethodPut, s.subscriptionPath(topic, sub), map[string]any{"messageId": map[string]int64{"ledgerId": -1, "entryId": -1}})
	if err != nil {
		return safeError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != 409 {
		return fmt.Errorf("Pulsar subscription creation returned HTTP %d", resp.StatusCode)
	}
	// The console's selected subscription is also the consumer subscription.
	// Drop existing WebSocket consumers so the next Receive binds the newly
	// selected durable subscription instead of silently reading the old one.
	s.mu.Lock()
	s.subscription = sub
	consumers := make([]*websocket.Conn, 0, len(s.consumers))
	for topic, conn := range s.consumers {
		consumers = append(consumers, conn)
		delete(s.consumers, topic)
	}
	s.mu.Unlock()
	for _, conn := range consumers {
		_ = conn.Close()
	}
	return nil
}

// DeleteSubscription removes a durable subscription from a persistent topic.
func (s *Session) DeleteSubscription(ctx context.Context, topic, sub string) error {
	if topic == "" || sub == "" || strings.ContainsAny(topic+sub, "\x00\r\n/") {
		return errors.New("invalid Pulsar subscription")
	}
	s.mu.Lock()
	conn := s.consumers[topic]
	delete(s.consumers, topic)
	if s.subscription == sub {
		s.subscription = ""
	}
	s.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
	resp, err := s.adminRequest(ctx, http.MethodDelete, s.subscriptionPath(topic, sub)+"?force=true")
	if err != nil {
		return safeError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("Pulsar subscription deletion returned HTTP %d", resp.StatusCode)
	}
	return nil
}
func (s *Session) ResetSubscriptionEarliest(ctx context.Context, topic, sub string) error {
	if topic == "" || sub == "" {
		return errors.New("topic and subscription are required")
	}
	reset := func(path string) error {
		resp, err := s.adminRequestJSON(ctx, http.MethodPost, path, map[string]any{"messageId": map[string]int64{"ledgerId": -1, "entryId": -1}})
		if err != nil {
			return safeError(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("Pulsar cursor reset returned HTTP %d", resp.StatusCode)
		}
		return nil
	}
	// Pulsar rejects reset-cursor on the logical partitioned topic. Its
	// subscriptions are materialized on each partition, so reset each concrete
	// topic when this profile is configured for partitioning.
	if n := s.partitionCountForTopic(ctx, topic); n > 1 {
		for i := 0; i < n; i++ {
			partition := fmt.Sprintf("%s-partition-%d", topic, i)
			if err := reset(s.subscriptionPath(partition, sub) + "/resetcursor"); err != nil {
				return err
			}
		}
		return nil
	}
	return reset(s.subscriptionPath(topic, sub) + "/resetcursor")
}
func (s *Session) SkipSubscriptionBacklog(ctx context.Context, topic, sub string) error {
	if topic == "" || sub == "" {
		return errors.New("topic and subscription are required")
	}
	skip := func(path string) error {
		resp, err := s.adminRequest(ctx, http.MethodPost, path)
		if err != nil {
			return safeError(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return fmt.Errorf("Pulsar backlog skip returned HTTP %d", resp.StatusCode)
		}
		return nil
	}
	if n := s.partitionCountForTopic(ctx, topic); n > 1 {
		for i := 0; i < n; i++ {
			if err := skip(s.subscriptionPath(fmt.Sprintf("%s-partition-%d", topic, i), sub) + "/skip_all"); err != nil {
				return err
			}
		}
		return nil
	}
	return skip(s.subscriptionPath(topic, sub) + "/skip_all")
}
func (s *Session) Publish(ctx context.Context, exchange, key string, body []byte) error {
	if key == "" || len(body) > 16<<20 {
		return errors.New("invalid Pulsar message")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return contract.ErrRevoked
	}
	s.topics[key] = struct{}{}
	s.mu.Unlock()
	u := s.wsBase() + "/ws/v2/producer/persistent/" + url.PathEscape(s.tenant) + "/" + url.PathEscape(s.namespace) + "/" + url.PathEscape(key)
	headers := http.Header{}
	if s.token != "" {
		headers.Set("Authorization", "Bearer "+s.token)
	}
	conn, _, err := s.ws.DialContext(ctx, u, headers)
	if err != nil {
		return safeError(err)
	}
	defer conn.Close()
	payload := map[string]string{"payload": base64.StdEncoding.EncodeToString(body)}
	if err = conn.WriteJSON(payload); err != nil {
		return safeError(err)
	}
	return nil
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
	conn := s.consumers[topic]
	if conn == nil {
		u := s.wsBase() + "/ws/v2/consumer/persistent/" + url.PathEscape(s.tenant) + "/" + url.PathEscape(s.namespace) + "/" + url.PathEscape(topic) + "/" + url.PathEscape(s.subscription)
		var err error
		headers := http.Header{}
		if s.token != "" {
			headers.Set("Authorization", "Bearer "+s.token)
		}
		conn, _, err = s.ws.DialContext(ctx, u, headers)
		if err != nil {
			s.mu.Unlock()
			return Message{}, safeError(err)
		}
		s.consumers[topic] = conn
	}
	s.mu.Unlock()
	type wire struct {
		MessageID string `json:"messageId"`
		Payload   string `json:"payload"`
	}
	_, data, err := conn.ReadMessage()
	if err != nil {
		return Message{}, safeError(err)
	}
	var w wire
	if err = json.Unmarshal(data, &w); err != nil {
		return Message{}, safeError(err)
	}
	body, err := base64.StdEncoding.DecodeString(w.Payload)
	if err != nil {
		return Message{}, safeError(err)
	}
	if w.MessageID != "" {
		_ = conn.WriteJSON(map[string]string{"messageId": w.MessageID})
	}
	return Message{Body: body, RoutingKey: topic, Exchange: topic}, nil
}
func safeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, contract.ErrRevoked) {
		return err
	}
	return fmt.Errorf("Pulsar connection failed")
}

var _ contract.Session = (*Session)(nil)
