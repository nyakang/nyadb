// Package influxdb accesses native InfluxDB 1.x/2.x InfluxQL and Flux APIs.
// Query bodies and complete bounded responses remain available as receipts.
package influxdb

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/nyakang/nyadb/internal/services/connections"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalid  = errors.New("invalid InfluxDB request")
	ErrProtocol = errors.New("invalid or unsupported InfluxDB response")
	ErrBounds   = errors.New("InfluxDB request or response exceeds bounds")
	ErrBusy     = errors.New("InfluxDB original request is still active")
	ErrRetired  = errors.New("InfluxDB connection retired; recover explicitly")
)

const RequestLimit = 1 << 20
const ResponseLimit = 16 << 20
const RowLimit = 100000

// Receipt excludes authentication headers. Submitted means handed to transport,
// not server acknowledgement. Cancellation stops the original HTTP reader; it
// does not establish server-side cancellation or permit an automatic retry.
type Receipt struct {
	Method, Path                string
	Request                     []byte
	Submitted, ResponseComplete bool
	Status                      int
	ContentType                 string
	Body                        []byte
}

func (r Receipt) Clone() Receipt {
	r.Request = bytes.Clone(r.Request)
	r.Body = bytes.Clone(r.Body)
	return r
}

type HTTPError struct{ Status int }

func (e *HTTPError) Error() string {
	return fmt.Sprintf("InfluxDB HTTP %d; inspect original receipt", e.Status)
}

type Interrupted struct{ Cause error }

func (e *Interrupted) Error() string        { return "InfluxDB original reader stopped; recover explicitly" }
func (e *Interrupted) Unwrap() error        { return e.Cause }
func (e *Interrupted) Is(target error) bool { return target == ErrRetired }

type Client struct {
	request         sync.Mutex
	operation, mu   sync.Mutex
	config          connections.InfluxDBConfig
	secret          string
	http            *http.Client
	ctx             context.Context
	cancel          context.CancelFunc
	closed, retired bool
}

// Open captures transport policy and validates native credentials. Failed probes
// retain their original receipts. Recovery always requires a new explicit Open.
func Open(ctx context.Context, config connections.InfluxDBConfig, secret string) (*Client, []Receipt, error) {
	if ctx == nil {
		return nil, nil, ErrInvalid
	}
	cfg, err := connections.NormalizeInfluxDBConfig(config)
	if err != nil {
		return nil, nil, err
	}
	if err = connections.ValidateInfluxDBCredential(cfg, secret); err != nil {
		return nil, nil, err
	}
	security, err := loadTLS(cfg)
	if err != nil {
		return nil, nil, err
	}
	return openCaptured(ctx, cfg, secret, security)
}

func openCaptured(ctx context.Context, cfg connections.InfluxDBConfig, secret string, security *tls.Config) (*Client, []Receipt, error) {
	if security != nil {
		security = security.Clone()
	}
	root, cancel := context.WithCancel(context.Background())
	transport := &http.Transport{Proxy: nil, TLSClientConfig: security, TLSHandshakeTimeout: time.Duration(cfg.ConnectTimeoutSeconds) * time.Second, DialContext: (&net.Dialer{Timeout: time.Duration(cfg.ConnectTimeoutSeconds) * time.Second}).DialContext, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10}
	c := &Client{config: cfg, secret: secret, ctx: root, cancel: cancel, http: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	_, receipts, err := c.Databases(ctx)
	if err != nil {
		c.Close()
		return nil, receipts, err
	}
	return c, receipts, nil
}
func (c *Client) Alive() bool { c.mu.Lock(); defer c.mu.Unlock(); return !c.closed && !c.retired }
func (c *Client) retire()     { c.mu.Lock(); c.retired = true; c.secret = ""; c.cancel(); c.mu.Unlock() }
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
func (c *Client) read(ctx context.Context, method, path string, body []byte, contentType, accept string) (Receipt, error) {
	r := Receipt{Method: method, Path: c.config.APIPath + path, Request: bytes.Clone(body)}
	if ctx == nil {
		return r, ErrInvalid
	}
	if len(body) > RequestLimit {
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
	req, e := http.NewRequestWithContext(child, method, c.config.Endpoint+r.Path, bytes.NewReader(r.Request))
	if e != nil {
		return r, ErrInvalid
	}
	req.GetBody = nil
	req.Header.Set("Accept", accept)
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	if c.config.Auth == "token" {
		req.Header.Set("Authorization", "Token "+secret)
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
		return interrupted(errors.New("InfluxDB HTTP transport failed"))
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
		return interrupted(errors.New("InfluxDB response interrupted"))
	}
	r.ResponseComplete = true
	if r.Status < 200 || r.Status >= 300 {
		if r.Status >= 500 {
			return interrupted(&HTTPError{Status: r.Status})
		}
		return r, &HTTPError{Status: r.Status}
	}
	kind, _, e := mime.ParseMediaType(r.ContentType)
	if e != nil || kind != accept {
		return interrupted(ErrProtocol)
	}
	return r, nil
}

func (c *Client) decoded(err error) error {
	var queryError *QueryError
	if err == nil || errors.As(err, &queryError) {
		return err
	}
	c.retire()
	return &Interrupted{Cause: err}
}
func validIdentity(s string) bool {
	return len(s) > 0 && len(s) <= 4096 && strings.TrimSpace(s) == s && validText(s)
}
