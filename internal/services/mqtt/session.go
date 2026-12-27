// Package mqtt provides the connection-only MQTT surface described by DBX.
// It performs a real MQTT 3.1.1 CONNECT/CONNACK exchange and exposes no SQL or
// object contracts because MQTT is a broker protocol rather than a database.
package mqtt

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

var (
	ErrInvalid  = errors.New("invalid MQTT connection")
	ErrProtocol = errors.New("invalid MQTT broker response")
)

type Session struct {
	mu     sync.Mutex
	id     int64
	conn   net.Conn
	closed bool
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
	d := net.Dialer{Timeout: 10 * time.Second}
	var c net.Conn
	if p.TLSMode == "require" || p.TLSMode == "verify-full" {
		tc := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: p.Host, InsecureSkipVerify: p.TLSMode == "require" || o.TLSSkipVerify} // #nosec G402 -- explicit MQTT skip-verify option.
		c, err = tls.DialWithDialer(&d, "tcp", addr, tc)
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
	return &Session{id: p.ID, conn: c}, nil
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
func safeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if strings.Contains(err.Error(), "rejected") {
		return err
	}
	return errors.New("MQTT connection failed")
}

var _ contract.Session = (*Session)(nil)
