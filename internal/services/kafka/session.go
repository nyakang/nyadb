// Package kafka provides the native Apache Kafka topic and message surface.
package kafka

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	kafkago "github.com/segmentio/kafka-go"
	"github.com/segmentio/kafka-go/sasl"
	"github.com/segmentio/kafka-go/sasl/plain"
	"github.com/segmentio/kafka-go/sasl/scram"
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
	Name       string `json:"name"`
	Messages   int    `json:"messages"`
	Consumers  int    `json:"consumers"`
	Partitions int    `json:"partitions"`
}
type Exchange struct {
	Name string `json:"name"`
	Type string `json:"type"`
}
type Subscription struct {
	Name             string
	Backlog          int64
	BacklogAvailable bool
	Consumers        int
}
type TopicPolicy struct {
	RetentionMillis int64
	CleanupPolicy   string
}

type Session struct {
	mu           sync.Mutex
	id           int64
	brokers      []string
	dialer       *kafkago.Dialer
	tlsEnabled   bool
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
		o := p.KafkaOptions
		serverName := o.ServerName
		if serverName == "" {
			serverName = p.Host
		}
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: serverName, InsecureSkipVerify: o.InsecureSkipVerify} // #nosec G402 -- explicit profile setting.
		if o.CAFile != "" {
			pool, poolErr := x509.SystemCertPool()
			if poolErr != nil || pool == nil {
				pool = x509.NewCertPool()
			}
			pem, readErr := os.ReadFile(o.CAFile)
			if readErr != nil {
				return nil, safeError(readErr)
			}
			if !pool.AppendCertsFromPEM(pem) {
				return nil, connections.ErrInvalid
			}
			tlsConfig.RootCAs = pool
		}
		if o.ClientCertFile != "" {
			cert, certErr := tls.LoadX509KeyPair(o.ClientCertFile, o.ClientKeyFile)
			if certErr != nil {
				return nil, safeError(certErr)
			}
			tlsConfig.Certificates = []tls.Certificate{cert}
		}
	}
	dialer := &kafkago.Dialer{Timeout: time.Duration(o.ConnectTimeoutSeconds) * time.Second, DualStack: true, TLS: tlsConfig}
	mechanism, saslErr := kafkaSASLMechanism(o.SASLMechanism, p.Username, password)
	if saslErr != nil {
		return nil, saslErr
	}
	dialer.SASLMechanism = mechanism
	address := net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port)))
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, safeError(err)
	}
	_ = conn.Close()
	return &Session{id: p.ID, brokers: []string{address}, dialer: dialer, tlsEnabled: p.TLSMode != "disable", groupID: o.GroupID, defaultTopic: o.Topic, readers: make(map[string]*kafkago.Reader)}, nil
}

func kafkaSASLMechanism(name, username, password string) (sasl.Mechanism, error) {
	switch name {
	case "", "none":
		return nil, nil
	case "plain":
		if username == "" {
			return nil, connections.ErrInvalid
		}
		return plain.Mechanism{Username: username, Password: password}, nil
	case "scram-sha-256":
		return scram.Mechanism(scram.SHA256, username, password)
	case "scram-sha-512":
		return scram.Mechanism(scram.SHA512, username, password)
	default:
		return nil, connections.ErrInvalid
	}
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
			out = append(out, Queue{Name: p.Topic, Partitions: len(partsForTopic(parts, p.Topic))})
		}
	}
	return out, nil
}

func partsForTopic(parts []kafkago.Partition, topic string) []kafkago.Partition {
	out := make([]kafkago.Partition, 0)
	for _, p := range parts {
		if p.Topic == topic {
			out = append(out, p)
		}
	}
	return out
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

// IncreasePartitions adds Kafka partitions. Kafka cannot safely reduce the
// partition count, so requests at or below the current count are rejected.
func (s *Session) IncreasePartitions(ctx context.Context, name string, total int) error {
	if name == "" || strings.ContainsAny(name, "\x00\r\n") || total < 1 {
		return ErrInvalid
	}
	c, err := s.conn(ctx)
	if err != nil {
		return safeError(err)
	}
	parts, err := c.ReadPartitions(name)
	controller, controllerErr := c.Controller()
	_ = c.Close()
	if err != nil {
		return safeError(err)
	}
	if controllerErr != nil {
		return safeError(controllerErr)
	}
	if total <= len(parts) {
		return ErrInvalid
	}
	s.mu.Lock()
	dialer := s.dialer
	address := s.brokers[0]
	tlsEnabled := s.tlsEnabled
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return contract.ErrRevoked
	}
	if controller.Host != "" && controller.Port > 0 {
		address = net.JoinHostPort(controller.Host, strconv.Itoa(controller.Port))
	}
	client := &kafkago.Client{Addr: kafkago.TCP(address), Timeout: 15 * time.Second}
	if tlsEnabled {
		client.Transport = &kafkago.Transport{Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, address)
		}, DialTimeout: 15 * time.Second}
	}
	request := &kafkago.CreatePartitionsRequest{Addr: kafkago.TCP(address), Topics: []kafkago.TopicPartitionsConfig{{Name: name, Count: int32(total)}}}
	var last error
	for attempt := 0; attempt < 8; attempt++ {
		result, requestErr := client.CreatePartitions(ctx, request)
		if requestErr != nil {
			last = requestErr
		} else if responseErr := result.Errors[name]; responseErr != nil {
			last = responseErr
		} else {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	return safeError(last)
}

func validTopicName(name string) bool {
	return strings.TrimSpace(name) != "" && !strings.ContainsAny(name, "\x00\r\n")
}

// TopicPolicy reads the broker's effective topic retention and cleanup policy.
func (s *Session) TopicPolicy(ctx context.Context, name string) (TopicPolicy, error) {
	if !validTopicName(name) {
		return TopicPolicy{}, ErrInvalid
	}
	client, address, err := s.adminClient()
	if err != nil {
		return TopicPolicy{}, err
	}
	response, err := client.DescribeConfigs(ctx, &kafkago.DescribeConfigsRequest{Addr: address, Resources: []kafkago.DescribeConfigRequestResource{{ResourceType: kafkago.ResourceTypeTopic, ResourceName: name}}})
	if err != nil {
		return TopicPolicy{}, safeError(err)
	}
	if len(response.Resources) != 1 {
		return TopicPolicy{}, errors.New("Kafka topic policy response missing topic")
	}
	resource := response.Resources[0]
	if resource.Error != nil {
		return TopicPolicy{}, safeError(resource.Error)
	}
	policy := TopicPolicy{RetentionMillis: -1, CleanupPolicy: "delete"}
	for _, entry := range resource.ConfigEntries {
		switch entry.ConfigName {
		case "retention.ms":
			if entry.ConfigValue != "" {
				policy.RetentionMillis, err = strconv.ParseInt(entry.ConfigValue, 10, 64)
				if err != nil {
					return TopicPolicy{}, safeError(err)
				}
			}
		case "cleanup.policy":
			if entry.ConfigValue != "" {
				policy.CleanupPolicy = entry.ConfigValue
			}
		}
	}
	return policy, nil
}

// SetTopicPolicy updates only supported topic-scoped retention settings.
func (s *Session) SetTopicPolicy(ctx context.Context, name string, retentionMillis int64, cleanupPolicy string) error {
	if !validTopicName(name) || (retentionMillis < 1000 && retentionMillis != -1) {
		return ErrInvalid
	}
	policy := strings.ToLower(strings.TrimSpace(cleanupPolicy))
	if policy != "delete" && policy != "compact" && policy != "compact,delete" && policy != "delete,compact" {
		return ErrInvalid
	}
	client, address, err := s.adminClient()
	if err != nil {
		return err
	}
	response, err := client.AlterConfigs(ctx, &kafkago.AlterConfigsRequest{Addr: address, Resources: []kafkago.AlterConfigRequestResource{{ResourceType: kafkago.ResourceTypeTopic, ResourceName: name, Configs: []kafkago.AlterConfigRequestConfig{{Name: "retention.ms", Value: strconv.FormatInt(retentionMillis, 10)}, {Name: "cleanup.policy", Value: policy}}}}})
	if err != nil {
		return safeError(err)
	}
	for _, responseErr := range response.Errors {
		if responseErr != nil {
			return safeError(responseErr)
		}
	}
	return nil
}

func (s *Session) adminClient() (*kafkago.Client, net.Addr, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, nil, contract.ErrRevoked
	}
	dialer, address, tlsEnabled := s.dialer, s.brokers[0], s.tlsEnabled
	s.mu.Unlock()
	client := &kafkago.Client{Addr: kafkago.TCP(address), Timeout: 15 * time.Second}
	if tlsEnabled {
		client.Transport = &kafkago.Transport{Dial: func(ctx context.Context, network, target string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, target)
		}, DialTimeout: 15 * time.Second}
	}
	return client, kafkago.TCP(address), nil
}

func (s *Session) Subscriptions(ctx context.Context, topic string) ([]Subscription, error) {
	if topic == "" || strings.ContainsAny(topic, "\x00\r\n") {
		return nil, ErrInvalid
	}
	client, address, err := s.adminClient()
	if err != nil {
		return nil, err
	}
	response, err := client.ListGroups(ctx, &kafkago.ListGroupsRequest{Addr: address})
	if err != nil {
		return nil, safeError(err)
	}
	if response.Error != nil {
		return nil, safeError(response.Error)
	}
	partsConn, err := s.conn(ctx)
	if err != nil {
		return nil, safeError(err)
	}
	parts, err := partsConn.ReadPartitions(topic)
	_ = partsConn.Close()
	if err != nil {
		return nil, safeError(err)
	}
	partitionIDs := make([]int, 0, len(parts))
	for _, part := range parts {
		partitionIDs = append(partitionIDs, part.ID)
	}
	endOffsets, err := client.ListOffsets(ctx, &kafkago.ListOffsetsRequest{Addr: address, Topics: map[string][]kafkago.OffsetRequest{topic: lastOffsetRequests(partitionIDs)}})
	if err != nil {
		return nil, safeError(err)
	}
	endByPartition := make(map[int]int64, len(partitionIDs))
	for _, end := range endOffsets.Topics[topic] {
		if end.Error == nil {
			endByPartition[end.Partition] = end.LastOffset
		}
	}
	out := make([]Subscription, 0, len(response.Groups))
	for _, group := range response.Groups {
		if group.GroupID == "" {
			continue
		}
		described, describeErr := client.DescribeGroups(ctx, &kafkago.DescribeGroupsRequest{Addr: address, GroupIDs: []string{group.GroupID}})
		members := 0
		assigned := false
		if describeErr == nil && len(described.Groups) > 0 && described.Groups[0].Error == nil {
			for _, member := range described.Groups[0].Members {
				for _, assignedTopic := range member.MemberAssignments.Topics {
					if assignedTopic.Topic == topic {
						assigned = true
						members++
						break
					}
				}
			}
		}
		committed, offsetErr := client.OffsetFetch(ctx, &kafkago.OffsetFetchRequest{Addr: address, GroupID: group.GroupID, Topics: map[string][]int{topic: partitionIDs}})
		var committedRows []kafkago.OffsetFetchPartition
		available := false
		backlog := int64(0)
		if offsetErr == nil && committed != nil && committed.Error == nil {
			committedRows = committed.Topics[topic]
			available = len(committedRows) > 0
		}
		for _, row := range committedRows {
			end, ok := endByPartition[row.Partition]
			if row.Error != nil || row.CommittedOffset < 0 || !ok {
				available = false
				continue
			}
			if end > row.CommittedOffset {
				backlog += end - row.CommittedOffset
			}
		}
		hasCommitted := false
		for _, row := range committedRows {
			if row.Error == nil && row.CommittedOffset >= 0 {
				hasCommitted = true
				break
			}
		}
		if !assigned && !hasCommitted {
			continue
		}
		out = append(out, Subscription{Name: group.GroupID, Backlog: backlog, BacklogAvailable: available, Consumers: members})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func lastOffsetRequests(partitions []int) []kafkago.OffsetRequest {
	out := make([]kafkago.OffsetRequest, 0, len(partitions))
	for _, partition := range partitions {
		out = append(out, kafkago.LastOffsetOf(partition))
	}
	return out
}

func (s *Session) DeleteSubscription(ctx context.Context, topic, group string) error {
	if group == "" || strings.ContainsAny(group, "\x00\r\n") {
		return ErrInvalid
	}
	s.mu.Lock()
	reader := s.readers[topic]
	delete(s.readers, topic)
	s.mu.Unlock()
	if reader != nil {
		_ = reader.Close()
	}
	client, address, err := s.adminClient()
	if err != nil {
		return err
	}
	response, err := client.DeleteGroups(ctx, &kafkago.DeleteGroupsRequest{Addr: address, GroupIDs: []string{group}})
	if err != nil {
		return safeError(err)
	}
	if groupErr := response.Errors[group]; groupErr != nil {
		return safeError(groupErr)
	}
	return nil
}

func (s *Session) CreateSubscription(ctx context.Context, topic, group string) error {
	if !validTopicName(topic) || !validTopicName(group) {
		return ErrInvalid
	}
	return nil
}

func (s *Session) commitSubscriptionOffsets(ctx context.Context, topic, group string, offsets map[int]int64) error {
	if !validTopicName(topic) || !validTopicName(group) || len(offsets) == 0 {
		return ErrInvalid
	}
	client, address, err := s.adminClient()
	if err != nil {
		return err
	}
	commits := make([]kafkago.OffsetCommit, 0, len(offsets))
	for partition, offset := range offsets {
		if partition < 0 || offset < 0 {
			return ErrInvalid
		}
		commits = append(commits, kafkago.OffsetCommit{Partition: partition, Offset: offset})
	}
	response, err := client.OffsetCommit(ctx, &kafkago.OffsetCommitRequest{Addr: address, GroupID: group, GenerationID: -1, Topics: map[string][]kafkago.OffsetCommit{topic: commits}})
	if err != nil {
		return safeError(err)
	}
	for _, rows := range response.Topics {
		for _, row := range rows {
			if row.Error != nil {
				return safeError(row.Error)
			}
		}
	}
	return nil
}

func (s *Session) closeTopicReader(topic string) {
	s.mu.Lock()
	reader := s.readers[topic]
	delete(s.readers, topic)
	s.mu.Unlock()
	if reader != nil {
		_ = reader.Close()
	}
}

func (s *Session) ResetSubscriptionEarliest(ctx context.Context, topic, group string) error {
	if !validTopicName(topic) || !validTopicName(group) {
		return ErrInvalid
	}
	conn, err := s.conn(ctx)
	if err != nil {
		return safeError(err)
	}
	parts, err := conn.ReadPartitions(topic)
	_ = conn.Close()
	if err != nil {
		return safeError(err)
	}
	offsets := make(map[int]int64, len(parts))
	for _, part := range parts {
		offsets[part.ID] = 0
	}
	s.closeTopicReader(topic)
	return s.commitSubscriptionOffsets(ctx, topic, group, offsets)
}

func (s *Session) SkipSubscriptionBacklog(ctx context.Context, topic, group string) error {
	if !validTopicName(topic) || !validTopicName(group) {
		return ErrInvalid
	}
	conn, err := s.conn(ctx)
	if err != nil {
		return safeError(err)
	}
	parts, err := conn.ReadPartitions(topic)
	_ = conn.Close()
	if err != nil {
		return safeError(err)
	}
	partitionIDs := make([]int, 0, len(parts))
	for _, part := range parts {
		partitionIDs = append(partitionIDs, part.ID)
	}
	client, address, err := s.adminClient()
	if err != nil {
		return err
	}
	response, err := client.ListOffsets(ctx, &kafkago.ListOffsetsRequest{Addr: address, Topics: map[string][]kafkago.OffsetRequest{topic: lastOffsetRequests(partitionIDs)}})
	if err != nil {
		return safeError(err)
	}
	offsets := make(map[int]int64, len(partitionIDs))
	for _, row := range response.Topics[topic] {
		if row.Error != nil || row.LastOffset < 0 {
			if row.Error != nil {
				return safeError(row.Error)
			}
			return ErrInvalid
		}
		offsets[row.Partition] = row.LastOffset
	}
	s.closeTopicReader(topic)
	return s.commitSubscriptionOffsets(ctx, topic, group, offsets)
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
		r = kafkago.NewReader(kafkago.ReaderConfig{Brokers: s.brokers, Topic: topic, GroupID: s.groupID, MinBytes: 1, MaxBytes: 16 << 20, MaxWait: 250 * time.Millisecond, StartOffset: kafkago.FirstOffset})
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
