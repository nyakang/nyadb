// Package victoriametrics reads native MetricsQL and metadata responses.
// API prefixes bind original tenant routes; metric names do not prove identity.
package victoriametrics

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
)

var (
	ErrInvalid  = errors.New("invalid VictoriaMetrics read request")
	ErrProtocol = errors.New("invalid or unsupported VictoriaMetrics response")
	ErrBounds   = errors.New("VictoriaMetrics request or response exceeds bounds")
	ErrNative   = errors.New("VictoriaMetrics returned native errors or partial data; inspect original receipt")
	ErrBusy     = errors.New("VictoriaMetrics original request is still active")
	ErrRetired  = errors.New("VictoriaMetrics connection retired; recover explicitly")
)

const RequestLimit = 1 << 20
const ResponseLimit = 16 << 20

// Receipt contains the complete original attempted read and bounded response.
// Submitted means handed to the transport, not server acknowledgement. Read-only
// POST endpoints cannot create unknown writes; cancellation is local only.
type Receipt struct {
	Method, Path, Form          string
	Submitted, ResponseComplete bool
	Status                      int
	ContentType                 string
	Body                        []byte
}

func (r Receipt) Clone() Receipt { r.Body = bytes.Clone(r.Body); return r }

type HTTPError struct{ Status int }

func (e *HTTPError) Error() string { return fmt.Sprintf("VictoriaMetrics HTTP %d", e.Status) }

type Interrupted struct{ Cause error }

func (e *Interrupted) Error() string {
	return "VictoriaMetrics original reader stopped; recover explicitly"
}
func (e *Interrupted) Unwrap() error        { return e.Cause }
func (e *Interrupted) Is(target error) bool { return target == ErrRetired }

type Client struct {
	operation, mu   sync.Mutex
	config          connections.VictoriaMetricsConfig
	secret          string
	http            *http.Client
	ctx             context.Context
	cancel          context.CancelFunc
	closed, retired bool
	buildInfo       Receipt
}

func Open(ctx context.Context, config connections.VictoriaMetricsConfig, secret string) (*Client, error) {
	if ctx == nil {
		return nil, ErrInvalid
	}
	cfg, e := connections.NormalizeVictoriaMetricsConfig(config)
	if e != nil {
		return nil, e
	}
	if e = connections.ValidateVictoriaMetricsCredential(cfg, secret); e != nil {
		return nil, e
	}
	security, e := loadTLS(cfg)
	if e != nil {
		return nil, e
	}
	return openCaptured(ctx, cfg, secret, security)
}

// openCaptured uses the session's original certificate bytes for every lease.
func openCaptured(ctx context.Context, cfg connections.VictoriaMetricsConfig, secret string, security *tls.Config) (*Client, error) {
	if security != nil {
		security = security.Clone()
	}
	root, cancel := context.WithCancel(context.Background())
	transport := &http.Transport{Proxy: nil, TLSClientConfig: security, TLSHandshakeTimeout: time.Duration(cfg.ConnectTimeoutSeconds) * time.Second, DialContext: (&net.Dialer{Timeout: time.Duration(cfg.ConnectTimeoutSeconds) * time.Second}).DialContext, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10}
	c := &Client{config: cfg, secret: secret, ctx: root, cancel: cancel, http: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	r, e := c.read(ctx, "/api/v1/status/buildinfo", nil)
	if e == nil {
		var data struct {
			Version string `json:"version"`
		}
		e = decodeData(r, &data)
		if e == nil && (data.Version == "" || len(data.Version) > 128) {
			e = ErrProtocol
		}
	}
	if e != nil {
		c.Close()
		return nil, e
	}
	c.buildInfo = r.Clone()
	return c, nil
}

// BuildInfo is the native compatibility response. Its version may be the
// Prometheus compatibility version, NOT the VictoriaMetrics product version.
func (c *Client) BuildInfo() Receipt { return c.buildInfo.Clone() }
func (c *Client) Alive() bool        { c.mu.Lock(); defer c.mu.Unlock(); return !c.closed && !c.retired }
func (c *Client) retire()            { c.mu.Lock(); c.retired = true; c.secret = ""; c.cancel(); c.mu.Unlock() }
func (c *Client) Close() {
	c.mu.Lock()
	c.closed = true
	c.secret = ""
	c.cancel()
	c.mu.Unlock()
	c.operation.Lock()
	defer c.operation.Unlock()
	if c.http != nil {
		c.http.CloseIdleConnections()
		c.http = nil
	}
}
func (c *Client) read(ctx context.Context, path string, fields url.Values) (Receipt, error) {
	r := Receipt{Method: "GET", Path: strings.TrimSuffix(c.config.APIPath, "/") + path}
	if fields != nil {
		r.Method = "POST"
		r.Form = fields.Encode()
	}
	if ctx == nil {
		return r, ErrInvalid
	}
	if len(r.Form) > RequestLimit {
		return r, ErrBounds
	}
	if !c.operation.TryLock() {
		return r, ErrBusy
	}
	defer c.operation.Unlock()
	c.mu.Lock()
	unavailable, secret := c.closed || c.retired, c.secret
	c.mu.Unlock()
	if unavailable {
		return r, ErrRetired
	}
	if e := ctx.Err(); e != nil {
		return r, e
	}
	child, cancel := context.WithTimeout(ctx, time.Duration(c.config.RequestTimeoutSeconds)*time.Second)
	defer cancel()
	stop := context.AfterFunc(c.ctx, cancel)
	defer stop()
	if e := child.Err(); e != nil {
		return r, e
	}
	req, e := http.NewRequestWithContext(child, r.Method, c.config.Endpoint+r.Path, strings.NewReader(r.Form))
	if e != nil {
		return r, ErrInvalid
	}
	req.GetBody = nil
	req.Header.Set("Accept", "application/json, application/stream+json")
	if fields != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if c.config.Auth == "basic" {
		req.SetBasicAuth(c.config.Username, secret)
	}
	interrupted := func(cause error) (Receipt, error) { c.retire(); return r, &Interrupted{Cause: cause} }
	r.Submitted = true
	response, e := c.http.Do(req)
	if e != nil {
		if child.Err() != nil {
			return interrupted(child.Err())
		}
		var cert *tls.CertificateVerificationError
		if errors.As(e, &cert) {
			return interrupted(ErrTLS)
		}
		return interrupted(errors.New("VictoriaMetrics HTTP transport failed"))
	}
	defer response.Body.Close()
	r.Status = response.StatusCode
	r.ContentType = response.Header.Get("Content-Type")
	r.Body, e = io.ReadAll(io.LimitReader(response.Body, ResponseLimit+1))
	if len(r.Body) > ResponseLimit {
		r.Body = r.Body[:ResponseLimit]
		return interrupted(ErrBounds)
	}
	if e != nil {
		return interrupted(errors.New("VictoriaMetrics response interrupted"))
	}
	r.ResponseComplete = true
	if r.Status < 200 || r.Status >= 300 {
		return r, &HTTPError{Status: r.Status}
	}
	kind, _, e := mime.ParseMediaType(r.ContentType)
	if e != nil || kind != "application/json" && kind != "application/stream+json" {
		return r, ErrProtocol
	}
	var envelope struct {
		Status  string          `json:"status"`
		Data    json.RawMessage `json:"data"`
		Partial bool            `json:"isPartial"`
		Error   string          `json:"error"`
	}
	if e = decode(r.Body, &envelope); e != nil {
		return r, e
	}
	if envelope.Status != "success" || envelope.Partial || envelope.Error != "" {
		return r, ErrNative
	}
	if len(envelope.Data) == 0 || bytes.Equal(envelope.Data, []byte("null")) {
		return r, ErrProtocol
	}
	return r, nil
}
func decode(raw []byte, target any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(target) != nil || d.Decode(new(any)) != io.EOF {
		return ErrProtocol
	}
	return nil
}
func decodeData(r Receipt, target any) error {
	var data struct {
		Data json.RawMessage `json:"data"`
	}
	if !r.ResponseComplete || decode(r.Body, &data) != nil {
		return ErrProtocol
	}
	return decode(data.Data, target)
}
