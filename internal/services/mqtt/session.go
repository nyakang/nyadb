// Package mqtt provides the connection-only MQTT surface described by DBX.
// It performs real MQTT 3.1.1/5 CONNECT and broker exchanges and exposes no SQL or
// object contracts because MQTT is a broker protocol rather than a database.
package mqtt

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

var (
	ErrInvalid  = errors.New("invalid MQTT connection")
	ErrProtocol = errors.New("invalid MQTT broker response")
)

// QoS is the MQTT delivery guarantee requested for a packet.
type QoS byte

const (
	QoSAtMostOnce  QoS = 0
	QoSAtLeastOnce QoS = 1
	QoSExactlyOnce QoS = 2
)

// SubscribeOptions controls the broker subscription granted for one filter.
// NoLocal is available in MQTT 5 only. Older protocol versions reject it.
type SubscribeOptions struct {
	QoS     QoS
	NoLocal bool
}

// Message is one received MQTT PUBLISH packet.
type Message struct {
	Topic   string
	Payload []byte
	QoS     QoS
	Retain  bool
	Dup     bool
}

// HistoryEntry retains the original direction and immutable payload for the
// bounded MQTT console history.
type HistoryEntry struct {
	Message
	Sent       bool
	ReceivedAt time.Time
}

type Session struct {
	mu        sync.Mutex
	ioMu      sync.Mutex
	id        int64
	conn      mqttConn
	closed    bool
	packet    uint16
	v5        bool
	topicMu   sync.Mutex
	topics    map[string]connections.MQTTTopic
	historyMu sync.Mutex
	history   []HistoryEntry
}

type mqttConn interface {
	io.ReadWriteCloser
	SetDeadline(time.Time) error
}

type websocketConn struct {
	conn *websocket.Conn
	mu   sync.Mutex
	read io.Reader
}

func (c *websocketConn) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for {
		if c.read == nil {
			kind, reader, err := c.conn.NextReader()
			if err != nil {
				return 0, err
			}
			if kind != websocket.BinaryMessage {
				_, _ = io.Copy(io.Discard, reader)
				continue
			}
			c.read = reader
		}
		n, err := c.read.Read(p)
		if err == io.EOF {
			c.read = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

func (c *websocketConn) Write(p []byte) (int, error) {
	if err := c.conn.WriteMessage(websocket.BinaryMessage, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *websocketConn) Close() error { return c.conn.Close() }
func (c *websocketConn) SetDeadline(t time.Time) error {
	if err := c.conn.SetReadDeadline(t); err != nil {
		return err
	}
	return c.conn.SetWriteDeadline(t)
}

func OpenSession(ctx context.Context, p connections.Profile, password string) (contract.Session, error) {
	p, err := connections.NormalizeProfile(p)
	if err != nil || p.Kind != connections.MQTT || p.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	if p.Host == "" || p.Port == 0 {
		return nil, connections.ErrInvalid
	}
	o := p.MQTTOptions
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	addr := net.JoinHostPort(p.Host, fmt.Sprint(p.Port))
	d := net.Dialer{Timeout: time.Duration(o.ConnectTimeoutSeconds) * time.Second}
	var c mqttConn
	var tlsConfig *tls.Config
	if p.TLSMode == "require" || p.TLSMode == "verify-full" {
		tlsConfig, err = loadTLSConfig(p, o)
		if err != nil {
			return nil, safeError(err)
		}
	}
	if o.Transport == "websocket" {
		c, err = dialWebSocket(ctx, p, o, tlsConfig)
	} else if tlsConfig != nil {
		c, err = tls.DialWithDialer(&d, "tcp", addr, tlsConfig)
	} else {
		c, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, safeError(err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(deadline)
	} else {
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	}
	if err = writeConnect(c, p.Username, password, o); err != nil {
		_ = c.Close()
		return nil, safeError(err)
	}
	if err = readConnack(c); err != nil {
		_ = c.Close()
		return nil, safeError(err)
	}
	_ = c.SetDeadline(time.Time{})
	if err := ctx.Err(); err != nil {
		_ = c.Close()
		return nil, err
	}
	s := &Session{id: p.ID, conn: c, v5: o.ProtocolVersion == "v5", topics: make(map[string]connections.MQTTTopic)}
	for _, topic := range o.SavedTopics {
		s.topics[topic.Topic] = topic
	}
	for _, topic := range o.SavedTopics {
		if topic.Enabled {
			if err := s.SubscribeWithOptions(ctx, topic.Topic, SubscribeOptions{QoS: QoS(topic.QoS), NoLocal: topic.NoLocal}); err != nil {
				_ = s.Close()
				return nil, safeError(err)
			}
		}
	}
	return s, nil
}

func dialWebSocket(ctx context.Context, p connections.Profile, o connections.MQTTOptions, tlsConfig *tls.Config) (mqttConn, error) {
	scheme := "ws"
	if p.TLSMode == "require" || p.TLSMode == "verify-full" {
		scheme = "wss"
	}
	u := url.URL{Scheme: scheme, Host: net.JoinHostPort(p.Host, fmt.Sprint(p.Port)), Path: o.WebSocketPath}
	d := websocket.Dialer{
		HandshakeTimeout: time.Duration(o.ConnectTimeoutSeconds) * time.Second,
		TLSClientConfig:  tlsConfig,
		Subprotocols:     []string{"mqtt"},
	}
	conn, _, err := d.DialContext(ctx, u.String(), nil)
	if err != nil {
		return nil, err
	}
	return &websocketConn{conn: conn}, nil
}

func loadTLSConfig(p connections.Profile, o connections.MQTTOptions) (*tls.Config, error) {
	c := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: p.Host, InsecureSkipVerify: p.TLSMode == "require" || o.TLSSkipVerify} // #nosec G402 -- explicit user setting.
	if o.CAFile != "" {
		pem, err := os.ReadFile(o.CAFile)
		if err != nil {
			return nil, err
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			return nil, ErrInvalid
		}
		c.RootCAs = roots
	}
	if o.ClientCertFile != "" {
		cert, err := tls.LoadX509KeyPair(o.ClientCertFile, o.ClientKeyFile)
		if err != nil {
			return nil, err
		}
		c.Certificates = []tls.Certificate{cert}
	}
	return c, nil
}

func writeConnect(w io.Writer, user, password string, o connections.MQTTOptions) error {
	payload := make([]byte, 0, 128)
	clientID := o.ClientID
	if clientID == "" {
		clientID = "NyaDB"
	}
	payload = appendUTF8(payload, clientID)
	flags := byte(0x02) // clean session
	if user != "" {
		flags |= 0x80
		if password != "" {
			flags |= 0x40
		}
	}
	level := byte(5)
	if o.ProtocolVersion == "v3" {
		level = 3
	} else if o.ProtocolVersion == "v4" {
		level = 4
	}
	variable := []byte{0, 4, 'M', 'Q', 'T', 'T', level, flags, byte(o.KeepAliveSeconds >> 8), byte(o.KeepAliveSeconds)}
	if level == 5 {
		variable = append(variable, 0)
	}
	packet := append(variable, payload...)
	if user != "" {
		packet = appendUTF8(packet, user)
		if password != "" {
			packet = appendUTF8(packet, password)
		}
	}
	header := []byte{0x10}
	header = append(header, encodeRemaining(len(packet))...)
	if _, err := w.Write(append(header, packet...)); err != nil {
		return err
	}
	return nil
}
func appendUTF8(dst []byte, s string) []byte {
	b := []byte(s)
	out := append(dst, byte(len(b)>>8), byte(len(b)))
	return append(out, b...)
}
func encodeRemaining(n int) []byte {
	var out []byte
	for {
		d := byte(n % 128)
		n /= 128
		if n > 0 {
			d |= 0x80
		}
		out = append(out, d)
		if n == 0 {
			return out
		}
	}
}
func readConnack(r io.Reader) error {
	var first [1]byte
	if _, err := io.ReadFull(r, first[:]); err != nil {
		return err
	}
	if first[0] != 0x20 {
		return ErrProtocol
	}
	remaining, err := readRemaining(r)
	if err != nil || remaining < 2 || remaining > 1<<20 {
		return ErrProtocol
	}
	body := make([]byte, remaining)
	if _, err := io.ReadFull(r, body); err != nil {
		return err
	}
	if body[0] != 0 {
		return fmt.Errorf("MQTT broker rejected connection (code %d)", body[0])
	}
	return nil
}

func readRemaining(r io.Reader) (int, error) {
	value, multiplier := 0, 1
	for i := 0; i < 4; i++ {
		var b [1]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, err
		}
		value += int(b[0]&127) * multiplier
		if b[0]&128 == 0 {
			return value, nil
		}
		multiplier *= 128
	}
	return 0, ErrProtocol
}
func (s *Session) ProfileID() int64                    { return s.id }
func (s *Session) Generation() uint64                  { return 1 }
func (s *Session) Capabilities() contract.Capabilities { return contract.Capabilities{} }
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	c := s.conn
	s.conn = nil
	s.mu.Unlock()
	if c != nil {
		return c.Close()
	}
	return nil
}

// Publish sends a QoS 0 MQTT message. The caller owns the original payload
// bytes and the method never retries an acknowledged or uncertain packet.
func (s *Session) Publish(ctx context.Context, topic string, payload []byte, retain bool) error {
	return s.PublishQoS(ctx, topic, payload, QoSAtMostOnce, retain)
}

// PublishQoS publishes a message and waits for the broker acknowledgement when
// QoS requires one. It never retries an uncertain packet.
func (s *Session) PublishQoS(ctx context.Context, topic string, payload []byte, qos QoS, retain bool) error {
	if !validTopicName(topic) || len(payload) > 268435455 || !validQoS(qos) {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	c, err := s.connection(ctx)
	if err != nil {
		return err
	}
	resetDeadline := setContextDeadline(c, ctx)
	defer resetDeadline()
	s.mu.Lock()
	id := uint16(0)
	if qos != QoSAtMostOnce {
		s.packet++
		if s.packet == 0 {
			s.packet = 1
		}
		id = s.packet
	}
	s.mu.Unlock()
	packet := appendUTF8(nil, topic)
	if qos != QoSAtMostOnce {
		packet = append(packet, byte(id>>8), byte(id))
	}
	if s.v5 {
		packet = append(packet, 0) // no PUBLISH properties
	}
	packet = append(packet, payload...)
	header := byte(0x30) | byte(qos)<<1
	if retain {
		header |= 1
	}
	if _, err = c.Write(append([]byte{header}, append(encodeRemaining(len(packet)), packet...)...)); err != nil {
		return safeError(err)
	}
	if qos == QoSAtMostOnce {
		s.recordHistory(Message{Topic: topic, Payload: payload, QoS: qos, Retain: retain}, true)
		return nil
	}
	want := byte(4)
	if qos == QoSExactlyOnce {
		want = 5
	}
	for {
		kind, body, err := readPacket(c)
		if err != nil {
			return safeError(err)
		}
		if kind != want || len(body) < 2 || uint16(body[0])<<8|uint16(body[1]) != id {
			continue
		}
		if qos == QoSAtLeastOnce {
			s.recordHistory(Message{Topic: topic, Payload: payload, QoS: qos, Retain: retain}, true)
			return nil
		}
		// QoS 2 uses PUBREC, PUBREL and PUBCOMP.
		rel := []byte{byte(id >> 8), byte(id)}
		if s.v5 {
			rel = append(rel, 0, 0) // success reason and empty properties
		}
		if _, err = c.Write(append([]byte{0x62}, append(encodeRemaining(len(rel)), rel...)...)); err != nil {
			return safeError(err)
		}
		for {
			kind, body, err = readPacket(c)
			if err != nil {
				return safeError(err)
			}
			if kind == 7 && len(body) >= 2 && uint16(body[0])<<8|uint16(body[1]) == id {
				s.recordHistory(Message{Topic: topic, Payload: payload, QoS: qos, Retain: retain}, true)
				return nil
			}
		}
	}
}

// Subscribe registers a QoS 0 topic filter and waits for the broker's SUBACK.
func (s *Session) Subscribe(ctx context.Context, filter string) error {
	return s.SubscribeWithOptions(ctx, filter, SubscribeOptions{})
}

// SubscribeWithOptions registers a topic filter and waits for its SUBACK.
func (s *Session) SubscribeWithOptions(ctx context.Context, filter string, o SubscribeOptions) error {
	if !validTopicFilter(filter) || !validQoS(o.QoS) || o.NoLocal && !s.v5 {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	c, err := s.connection(ctx)
	if err != nil {
		return err
	}
	resetDeadline := setContextDeadline(c, ctx)
	defer resetDeadline()
	s.mu.Lock()
	s.packet++
	if s.packet == 0 {
		s.packet = 1
	}
	id := s.packet
	s.mu.Unlock()
	packet := []byte{byte(id >> 8), byte(id)}
	if s.v5 {
		packet = append(packet, 0)
	}
	packet = append(packet, byte(len(filter)>>8), byte(len(filter)))
	packet = append(packet, filter...)
	options := byte(o.QoS)
	if o.NoLocal {
		options |= 1 << 2
	}
	packet = append(packet, options)
	if _, err = c.Write(append([]byte{0x82}, append(encodeRemaining(len(packet)), packet...)...)); err != nil {
		return safeError(err)
	}
	kind, body, err := readPacket(c)
	if err != nil {
		return safeError(err)
	}
	if kind != 9 || len(body) < 3 || uint16(body[0])<<8|uint16(body[1]) != id || body[2] == 0x80 || len(body) >= 4 && body[3] == 0x80 {
		return fmt.Errorf("MQTT SUBACK mismatch kind=%d bytes=%v id=%d", kind, body, id)
	}
	return nil
}

// Unsubscribe removes one topic filter and waits for its UNSUBACK.
func (s *Session) Unsubscribe(ctx context.Context, filter string) error {
	if !validTopicFilter(filter) {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	c, err := s.connection(ctx)
	if err != nil {
		return err
	}
	resetDeadline := setContextDeadline(c, ctx)
	defer resetDeadline()
	s.mu.Lock()
	s.packet++
	if s.packet == 0 {
		s.packet = 1
	}
	id := s.packet
	s.mu.Unlock()
	packet := []byte{byte(id >> 8), byte(id)}
	if s.v5 {
		packet = append(packet, 0)
	}
	packet = append(packet, byte(len(filter)>>8), byte(len(filter)))
	packet = append(packet, filter...)
	if _, err = c.Write(append([]byte{0xA2}, append(encodeRemaining(len(packet)), packet...)...)); err != nil {
		return safeError(err)
	}
	for {
		kind, body, e := readPacket(c)
		if e != nil {
			return safeError(e)
		}
		if kind == 11 && len(body) >= 2 && uint16(body[0])<<8|uint16(body[1]) == id {
			return nil
		}
	}
}

// SaveTopic updates one non-secret subscription configuration. Enabled topics
// are subscribed immediately and become part of the next reconnect snapshot.
func (s *Session) SaveTopic(ctx context.Context, topic connections.MQTTTopic) error {
	if !validTopicFilter(topic.Topic) || topic.QoS < 0 || topic.QoS > 2 || len(topic.Alias) > 128 || strings.ContainsAny(topic.Alias, "\x00\r\n") {
		return ErrInvalid
	}
	s.topicMu.Lock()
	if s.topics == nil {
		s.topics = make(map[string]connections.MQTTTopic)
	}
	old, hadOld := s.topics[topic.Topic]
	s.topicMu.Unlock()
	if hadOld && old.Enabled && !topic.Enabled {
		if err := s.Unsubscribe(ctx, topic.Topic); err != nil {
			return err
		}
	}
	if topic.Enabled {
		if err := s.SubscribeWithOptions(ctx, topic.Topic, SubscribeOptions{QoS: QoS(topic.QoS), NoLocal: topic.NoLocal}); err != nil {
			return err
		}
	}
	s.topicMu.Lock()
	s.topics[topic.Topic] = topic
	s.topicMu.Unlock()
	return nil
}

// DeleteTopic removes one saved subscription and cancels it at the broker.
func (s *Session) DeleteTopic(ctx context.Context, filter string) error {
	if !validTopicFilter(filter) {
		return ErrInvalid
	}
	s.topicMu.Lock()
	topic, ok := s.topics[filter]
	s.topicMu.Unlock()
	if !ok {
		return contract.ErrRevoked
	}
	if topic.Enabled {
		if err := s.Unsubscribe(ctx, filter); err != nil {
			return err
		}
	}
	s.topicMu.Lock()
	delete(s.topics, filter)
	s.topicMu.Unlock()
	return nil
}

// Topics returns a deterministic copy of saved subscription configurations.
func (s *Session) Topics() []connections.MQTTTopic {
	s.topicMu.Lock()
	items := make([]connections.MQTTTopic, 0, len(s.topics))
	for _, topic := range s.topics {
		items = append(items, topic)
	}
	s.topicMu.Unlock()
	sort.Slice(items, func(i, j int) bool { return items[i].Topic < items[j].Topic })
	return items
}

// Messages returns the newest bounded history entries matching filter. The
// returned payloads are copies owned by the caller.
func (s *Session) Messages(filter string, limit int) []HistoryEntry {
	if filter != "" && !validTopicFilter(filter) {
		return nil
	}
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	items := make([]HistoryEntry, 0, len(s.history))
	for i := len(s.history) - 1; i >= 0 && (limit <= 0 || len(items) < limit); i-- {
		entry := s.history[i]
		if filter != "" && !topicMatchesFilter(entry.Topic, filter) {
			continue
		}
		entry.Payload = append([]byte(nil), entry.Payload...)
		items = append(items, entry)
	}
	return items
}

// ClearMessages drops only local history. It never sends a broker command.
func (s *Session) ClearMessages() {
	s.historyMu.Lock()
	s.history = nil
	s.historyMu.Unlock()
}

// Receive waits for the next QoS 0 PUBLISH packet. It ignores broker control
// packets while preserving the original connection and cancellation boundary.
func (s *Session) Receive(ctx context.Context) (string, []byte, error) {
	m, err := s.ReceiveMessage(ctx)
	if err != nil {
		return "", nil, err
	}
	return m.Topic, m.Payload, nil
}

// ReceiveMessage waits for a PUBLISH and acknowledges QoS 1/2 deliveries.
func (s *Session) ReceiveMessage(ctx context.Context) (Message, error) {
	s.ioMu.Lock()
	defer s.ioMu.Unlock()
	c, err := s.connection(ctx)
	if err != nil {
		return Message{}, err
	}
	resetDeadline := setContextDeadline(c, ctx)
	defer resetDeadline()
	for {
		header, body, err := readFrame(c)
		if err != nil {
			return Message{}, safeError(err)
		}
		if header>>4 != 3 {
			continue
		}
		qos := QoS((header >> 1) & 3)
		if qos == 3 {
			return Message{}, ErrProtocol
		}
		if len(body) < 2 {
			return Message{}, ErrProtocol
		}
		n := int(body[0])<<8 | int(body[1])
		offset := 2 + n
		if n == 0 || len(body) < offset || !utf8.Valid(body[2:offset]) {
			return Message{}, ErrProtocol
		}
		id := uint16(0)
		if qos > 0 {
			if len(body) < offset+2 {
				return Message{}, ErrProtocol
			}
			id = uint16(body[offset])<<8 | uint16(body[offset+1])
			offset += 2
			if id == 0 {
				return Message{}, ErrProtocol
			}
		}
		if s.v5 {
			props, used, ok := decodeRemaining(body[offset:])
			if !ok || props > len(body)-offset-used {
				return Message{}, ErrProtocol
			}
			offset += used + props
		}
		if offset > len(body) {
			return Message{}, ErrProtocol
		}
		message := Message{Topic: string(body[2 : 2+n]), Payload: append([]byte(nil), body[offset:]...), QoS: qos, Retain: header&1 != 0, Dup: header&8 != 0}
		if qos == QoSAtLeastOnce {
			ack := []byte{byte(id >> 8), byte(id)}
			if _, err := c.Write(append([]byte{0x40}, append(encodeRemaining(len(ack)), ack...)...)); err != nil {
				return Message{}, safeError(err)
			}
		} else if qos == QoSExactlyOnce {
			rec := []byte{byte(id >> 8), byte(id)}
			if _, err := c.Write(append([]byte{0x50}, append(encodeRemaining(len(rec)), rec...)...)); err != nil {
				return Message{}, safeError(err)
			}
			for {
				next, packet, err := readFrame(c)
				if err != nil {
					return Message{}, safeError(err)
				}
				if next>>4 != 6 || len(packet) < 2 || uint16(packet[0])<<8|uint16(packet[1]) != id {
					continue
				}
				comp := []byte{byte(id >> 8), byte(id)}
				if _, err := c.Write(append([]byte{0x70}, append(encodeRemaining(len(comp)), comp...)...)); err != nil {
					return Message{}, safeError(err)
				}
				break
			}
		}
		s.recordHistory(message, false)
		return message, nil
	}
}

func (s *Session) recordHistory(message Message, sent bool) {
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	s.history = append(s.history, HistoryEntry{Message: Message{Topic: message.Topic, Payload: append([]byte(nil), message.Payload...), QoS: message.QoS, Retain: message.Retain, Dup: message.Dup}, Sent: sent, ReceivedAt: time.Now().UTC()})
	if len(s.history) > 200 {
		s.history = append([]HistoryEntry(nil), s.history[len(s.history)-200:]...)
	}
}

func topicMatchesFilter(topic, filter string) bool {
	topics, filters := strings.Split(topic, "/"), strings.Split(filter, "/")
	for i, part := range filters {
		if part == "#" {
			return i == len(filters)-1
		}
		if i >= len(topics) {
			return false
		}
		if part != "+" && part != topics[i] {
			return false
		}
	}
	return len(topics) == len(filters)
}

func validQoS(q QoS) bool { return q <= QoSExactlyOnce }
func validTopicName(topic string) bool {
	return topic != "" && len(topic) <= 65535 && utf8.ValidString(topic) && !strings.ContainsAny(topic, "\x00+#")
}
func validTopicFilter(filter string) bool {
	if filter == "" || len(filter) > 65535 || !utf8.ValidString(filter) || strings.ContainsRune(filter, 0) {
		return false
	}
	parts := strings.Split(filter, "/")
	for i, part := range parts {
		if part == "#" {
			if i != len(parts)-1 {
				return false
			}
			continue
		}
		if strings.ContainsAny(part, "#+") {
			if part != "+" {
				return false
			}
		}
	}
	return true
}

func setContextDeadline(c mqttConn, ctx context.Context) func() {
	if deadline, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(deadline)
		return func() { _ = c.SetDeadline(time.Time{}) }
	}
	return func() {}
}

func decodeRemaining(buf []byte) (value, used int, ok bool) {
	multiplier := 1
	for i, b := range buf {
		if i == 4 {
			return 0, 0, false
		}
		value += int(b&127) * multiplier
		if b&128 == 0 {
			return value, i + 1, true
		}
		multiplier *= 128
	}
	return 0, 0, false
}

func (s *Session) connection(ctx context.Context) (mqttConn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.conn == nil {
		return nil, contract.ErrRevoked
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.conn, nil
}

func readPacket(r io.Reader) (byte, []byte, error) {
	header, body, err := readFrame(r)
	if err != nil {
		return 0, nil, err
	}
	return header >> 4, body, nil
}

func readFrame(r io.Reader) (byte, []byte, error) {
	var h [1]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	n, err := readRemaining(r)
	if err != nil || n > 16<<20 {
		return 0, nil, ErrProtocol
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return 0, nil, err
	}
	return h[0], body, nil
}
func safeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return context.DeadlineExceeded
	}
	if strings.Contains(err.Error(), "rejected") {
		return err
	}
	return errors.New("MQTT connection failed")
}

var _ contract.Session = (*Session)(nil)
