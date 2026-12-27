// Package nacos implements the connection-only Nacos surface declared by DBX.
// The provider performs a real Nacos health request and optional username/password
// login. Namespace and configuration workspaces remain separate follow-up work.
package nacos

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

var (
	ErrInvalid  = errors.New("invalid Nacos connection")
	ErrProtocol = errors.New("invalid Nacos response")
)

type Session struct {
	mu     sync.Mutex
	id     int64
	client *http.Client
	base   string
	token  string
	closed bool
}

func OpenSession(ctx context.Context, p connections.Profile, password string) (contract.Session, error) {
	if ctx == nil {
		return nil, connections.ErrInvalid
	}
	p, err := connections.NormalizeProfile(p)
	if err != nil || p.Kind != connections.Nacos || p.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	o := p.NacosOptions
	scheme := "http"
	if p.TLSMode != "disable" {
		scheme = "https"
	}
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: time.Duration(o.ConnectTimeoutSeconds) * time.Second}).DialContext, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: p.Host, InsecureSkipVerify: p.TLSMode == "require" || o.TLSSkipVerify}} // #nosec G402 -- explicit user setting.
	root := scheme + "://" + net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))) + o.ContextPath
	s := &Session{id: p.ID, client: &http.Client{Transport: transport, Timeout: time.Duration(o.RequestTimeoutSeconds) * time.Second}, base: strings.TrimRight(root, "/")}
	if err := s.health(ctx, ""); err != nil && p.Username != "" {
		token, loginErr := s.login(ctx, p.Username, password)
		if loginErr != nil {
			_ = s.Close()
			return nil, safeError(loginErr)
		}
		s.token = token
		if err = s.health(ctx, token); err != nil {
			_ = s.Close()
			return nil, safeError(err)
		}
	} else if err != nil {
		_ = s.Close()
		return nil, safeError(err)
	}
	return s, nil
}

func (s *Session) health(ctx context.Context, token string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/v1/ns/operator/metrics", nil)
	if err != nil {
		return err
	}
	if token != "" {
		q := req.URL.Query()
		q.Set("accessToken", token)
		req.URL.RawQuery = q.Encode()
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Nacos health returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (s *Session) login(ctx context.Context, user, password string) (string, error) {
	body := strings.NewReader(url.Values{"username": {user}, "password": {password}}.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/v1/auth/login", body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("Nacos login returned HTTP %d", resp.StatusCode)
	}
	var out struct {
		AccessToken string `json:"accessToken"`
	}
	if json.Unmarshal(raw, &out) != nil || out.AccessToken == "" {
		return "", ErrProtocol
	}
	return out.AccessToken, nil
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
	s.token = ""
	s.mu.Unlock()
	if t, ok := s.client.Transport.(*http.Transport); ok {
		t.CloseIdleConnections()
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
	if strings.Contains(err.Error(), "HTTP") {
		return err
	}
	return errors.New("Nacos connection failed")
}

var _ contract.Session = (*Session)(nil)
