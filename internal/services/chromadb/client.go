// Package chromadb retains original HTTP API v2 receipts and native scoped
// identities. A reported version is neither a server incarnation nor evidence
// that the server enforced a supplied credential.
package chromadb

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
	"sync"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
)

var (
	ErrInvalid  = errors.New("invalid ChromaDB request")
	ErrProtocol = errors.New("invalid or unsupported ChromaDB response")
	ErrBounds   = errors.New("ChromaDB request or response exceeds bounds")
	ErrBusy     = errors.New("ChromaDB original request is still active")
	ErrRetired  = errors.New("ChromaDB connection retired; recover explicitly without replay")
	ErrIdentity = errors.New("ChromaDB original collection identity changed")
)

const RequestLimit = 8 << 20
const ResponseLimit = 16 << 20

type Request struct {
	Method, Path string
	Body         []byte
}

func (r Request) Clone() Request { r.Body = bytes.Clone(r.Body); return r }

// Receipt keeps exact response bytes even on native error or projection error.
// ResponseComplete means the original HTTP response ended, not transaction
// atomicity, server cancellation, or successful independent write readback.
type Receipt struct {
	Request                                          Request
	Submitted, ResponseComplete, WriteOutcomeUnknown bool
	Status                                           int
	ContentType                                      string
	Body                                             []byte
}

func (r Receipt) Clone() Receipt {
	r.Request = r.Request.Clone()
	r.Body = bytes.Clone(r.Body)
	return r
}

type HTTPError struct{ Status int }

func (e *HTTPError) Error() string { return fmt.Sprintf("ChromaDB HTTP %d", e.Status) }

type Interrupted struct{ Cause error }

func (e *Interrupted) Error() string {
	return "ChromaDB original HTTP executor stopped; verify writes and recover without replay"
}
func (e *Interrupted) Unwrap() error        { return e.Cause }
func (e *Interrupted) Is(target error) bool { return target == ErrRetired }

type Client struct {
	operation, mu   sync.Mutex
	config          connections.ChromaConfig
	secret, version string
	securityBinding string
	http            *http.Client
	ctx             context.Context
	cancel          context.CancelFunc
	closed, retired bool
}

func Open(ctx context.Context, config connections.ChromaConfig, secret string) (*Client, error) {
	if ctx == nil {
		return nil, ErrInvalid
	}
	cfg, e := connections.NormalizeChromaConfig(config)
	if e != nil {
		return nil, e
	}
	if e = connections.ValidateChromaCredential(cfg, secret); e != nil {
		return nil, e
	}
	tlsConfig, binding, e := loadTLS(cfg)
	if e != nil {
		return nil, e
	}
	return openCaptured(ctx, cfg, secret, tlsConfig, binding)
}

func openCaptured(ctx context.Context, cfg connections.ChromaConfig, secret string, tlsConfig *tls.Config, binding string) (*Client, error) {
	root, cancel := context.WithCancel(context.Background())
	if tlsConfig != nil {
		tlsConfig = tlsConfig.Clone()
	}
	transport := &http.Transport{Proxy: nil, TLSClientConfig: tlsConfig, TLSHandshakeTimeout: time.Duration(cfg.ConnectTimeoutSeconds) * time.Second, DialContext: (&net.Dialer{Timeout: time.Duration(cfg.ConnectTimeoutSeconds) * time.Second}).DialContext, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10}
	c := &Client{config: cfg, secret: secret, securityBinding: binding, ctx: root, cancel: cancel, http: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	r, e := c.Do(ctx, Request{Method: "GET", Path: "/api/v2/version"})
	if e == nil {
		e = decode(r.Body, &c.version)
	}
	if e == nil && (c.version == "" || len(c.version) > 64) {
		e = ErrProtocol
	}
	if e == nil {
		_, _, e = c.Collections(ctx, 0, 1)
	}
	if e != nil {
		c.Close()
		return nil, e
	}
	return c, nil
}

func (c *Client) Version() string { return c.version }
func (c *Client) Alive() bool     { c.mu.Lock(); defer c.mu.Unlock(); return !c.closed && !c.retired }
func (c *Client) retire()         { c.mu.Lock(); c.retired = true; c.secret = ""; c.cancel(); c.mu.Unlock() }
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
		// The transport may finish private dialing goroutines after Do returns.
		// Drop our reference without mutating their immutable TLS configuration.
		c.http = nil
	}
}

func (c *Client) Do(ctx context.Context, request Request) (Receipt, error) {
	r := request.Clone()
	result := Receipt{Request: r}
	if ctx == nil {
		return result, ErrInvalid
	}
	if e := validateRequest(r); e != nil {
		return result, e
	}
	if !c.operation.TryLock() {
		return result, ErrBusy
	}
	defer c.operation.Unlock()
	c.mu.Lock()
	unavailable, secret := c.closed || c.retired, c.secret
	c.mu.Unlock()
	if unavailable {
		return result, ErrRetired
	}
	if e := ctx.Err(); e != nil {
		return result, e
	}
	child, cancel := context.WithTimeout(ctx, time.Duration(c.config.RequestTimeoutSeconds)*time.Second)
	defer cancel()
	stop := context.AfterFunc(c.ctx, cancel)
	defer stop()
	if e := child.Err(); e != nil {
		return result, e
	}
	req, e := http.NewRequestWithContext(child, r.Method, c.config.Endpoint+r.Path, bytes.NewReader(r.Body))
	if e != nil {
		return result, ErrInvalid
	}
	req.GetBody = nil // Never replay a mutating request or follow a redirect.
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.config.Auth == "token" {
		req.Header.Set("X-Chroma-Token", secret)
	}
	read := c.readOnly(r)
	interrupted := func(cause error) (Receipt, error) {
		result.WriteOutcomeUnknown = !read
		c.retire()
		return result, &Interrupted{Cause: cause}
	}
	result.Submitted = true
	response, e := c.http.Do(req)
	if e != nil {
		if child.Err() != nil {
			return interrupted(child.Err())
		}
		var verification *tls.CertificateVerificationError
		if errors.As(e, &verification) {
			return interrupted(ErrTLSVerification)
		}
		return interrupted(errors.New("ChromaDB HTTP transport failed"))
	}
	defer response.Body.Close()
	result.Status = response.StatusCode
	result.ContentType = response.Header.Get("Content-Type")
	result.Body, e = io.ReadAll(io.LimitReader(response.Body, ResponseLimit+1))
	if len(result.Body) > ResponseLimit {
		result.Body = result.Body[:ResponseLimit]
		return interrupted(ErrBounds)
	}
	if e != nil {
		return interrupted(errors.New("ChromaDB response interrupted"))
	}
	result.ResponseComplete = true
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		// Generic error responses cannot prove that a multi-record write had
		// no effects. Preserve the reply and require an explicit new client.
		if !read {
			result.WriteOutcomeUnknown = true
			c.retire()
		}
		return result, &HTTPError{Status: response.StatusCode}
	}
	if len(result.Body) > 0 {
		kind, _, e := mime.ParseMediaType(result.ContentType)
		if e != nil || kind != "application/json" || !json.Valid(result.Body) {
			if !read {
				result.WriteOutcomeUnknown = true
				c.retire()
			}
			return result, ErrProtocol
		}
	}
	return result, nil
}

func decode(raw []byte, value any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(value) != nil || d.Decode(new(any)) != io.EOF {
		return ErrProtocol
	}
	return nil
}
