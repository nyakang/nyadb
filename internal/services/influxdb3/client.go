// Package influxdb3 accesses the original InfluxDB 3 HTTP SQL and metadata APIs.
// Query bodies and complete bounded responses remain available as receipts.
package influxdb3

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
	ErrInvalid  = errors.New("invalid InfluxDB 3 request")
	ErrProtocol = errors.New("invalid or unsupported InfluxDB 3 response")
	ErrBounds   = errors.New("InfluxDB 3 request or response exceeds bounds")
	ErrBusy     = errors.New("InfluxDB 3 original request is still active")
	ErrRetired  = errors.New("InfluxDB 3 connection retired; recover explicitly")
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
	return fmt.Sprintf("InfluxDB 3 HTTP %d; inspect original receipt", e.Status)
}

type Interrupted struct{ Cause error }

func (e *Interrupted) Error() string        { return "InfluxDB 3 original reader stopped; recover explicitly" }
func (e *Interrupted) Unwrap() error        { return e.Cause }
func (e *Interrupted) Is(target error) bool { return target == ErrRetired }

type Client struct {
	operation, mu   sync.Mutex
	config          connections.InfluxDB3Config
	secret          string
	http            *http.Client
	ctx             context.Context
	cancel          context.CancelFunc
	closed, retired bool
}

// Open probes SELECT 1 through the same SQL route used by all later queries.
// An omitted database is resolved from native metadata, preferring a user DB.
// Failed probes return all original attempted receipts and close their client.
func Open(ctx context.Context, config connections.InfluxDB3Config, secret string) (*Client, []Receipt, error) {
	if ctx == nil {
		return nil, nil, ErrInvalid
	}
	cfg, e := connections.NormalizeInfluxDB3Config(config)
	if e != nil {
		return nil, nil, e
	}
	if e = connections.ValidateInfluxDB3Credential(cfg, secret); e != nil {
		return nil, nil, e
	}
	security, e := loadTLS(cfg)
	if e != nil {
		return nil, nil, e
	}
	return openCaptured(ctx, cfg, secret, security)
}

func openCaptured(ctx context.Context, cfg connections.InfluxDB3Config, secret string, security *tls.Config) (*Client, []Receipt, error) {
	if security != nil {
		security = security.Clone()
	}
	root, cancel := context.WithCancel(context.Background())
	transport := &http.Transport{Proxy: nil, TLSClientConfig: security, TLSHandshakeTimeout: time.Duration(cfg.ConnectTimeoutSeconds) * time.Second, DialContext: (&net.Dialer{Timeout: time.Duration(cfg.ConnectTimeoutSeconds) * time.Second}).DialContext, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10}
	c := &Client{config: cfg, secret: secret, ctx: root, cancel: cancel, http: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	receipts := []Receipt{}
	fail := func(e error) (*Client, []Receipt, error) { c.Close(); return nil, receipts, e }
	db := cfg.Database
	if db == "" {
		names, r, e := c.Databases(ctx)
		receipts = append(receipts, r.Clone())
		if e != nil {
			return fail(e)
		}
		db = "_internal"
		for _, name := range names {
			if name != "_internal" {
				db = name
				break
			}
		}
	}
	rows, r, e := c.Query(ctx, db, "SELECT 1")
	receipts = append(receipts, r.Clone())
	if e != nil {
		return fail(e)
	}
	if len(rows) != 1 || len(rows[0]) != 1 || string(rows[0][0].Value) != "1" {
		return fail(ErrProtocol)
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
func (c *Client) read(ctx context.Context, method, path string, body []byte) (Receipt, error) {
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
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.config.Auth == "token" {
		req.Header.Set("Authorization", "Bearer "+secret)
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
		return interrupted(errors.New("InfluxDB 3 HTTP transport failed"))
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
		return interrupted(errors.New("InfluxDB 3 response interrupted"))
	}
	r.ResponseComplete = true
	if r.Status < 200 || r.Status >= 300 {
		return r, &HTTPError{Status: r.Status}
	}
	kind, _, e := mime.ParseMediaType(r.ContentType)
	if e != nil || kind != "application/json" {
		return r, ErrProtocol
	}
	return r, nil
}
func validIdentity(s string) bool {
	return len(s) > 0 && len(s) <= 4096 && strings.TrimSpace(s) == s && validText(s)
}
