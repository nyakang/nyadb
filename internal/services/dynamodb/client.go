// Package dynamodb executes original native requests without retry or replay.
// Public providers and SQL/workspace integration are separate acceptance steps.
package dynamodb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/nyakang/nyadb/internal/services/connections"
)

const RequestLimit = 8 << 20
const ResponseLimit = 16 << 20

var (
	ErrInvalid  = errors.New("invalid DynamoDB request")
	ErrProtocol = errors.New("invalid DynamoDB response")
	ErrBounds   = errors.New("DynamoDB request or response exceeds bounds")
	ErrBusy     = errors.New("original DynamoDB executor is active")
	ErrRetired  = errors.New("DynamoDB connection retired; recover explicitly without replay")
	ErrTLS      = errors.New("invalid DynamoDB TLS certificate configuration")
)

type Request struct {
	Operation string
	Body      json.RawMessage
}

func (r Request) Clone() Request { r.Body = bytes.Clone(r.Body); return r }

type Receipt struct {
	Request                                          Request
	Submitted, ResponseComplete, WriteOutcomeUnknown bool
	Status                                           int
	Body                                             []byte
}

func (r Receipt) Clone() Receipt {
	r.Request = r.Request.Clone()
	r.Body = bytes.Clone(r.Body)
	return r
}

type NativeError struct {
	Code   string
	Status int
}

func (e *NativeError) Error() string {
	return fmt.Sprintf("DynamoDB native rejection (HTTP %d)", e.Status)
}

type Interrupted struct{ Cause error }

func (e *Interrupted) Error() string {
	return "DynamoDB executor stopped; retain original receipt and verify without replay"
}
func (e *Interrupted) Unwrap() error        { return e.Cause }
func (e *Interrupted) Is(target error) bool { return target == ErrRetired }

func ReadOnly(r Request) bool {
	switch r.Operation {
	case "ListTables", "DescribeTable", "GetItem", "BatchGetItem", "Query", "Scan":
		return true
	case "ExecuteStatement":
		var body map[string]json.RawMessage
		if decodeNativeJSON(r.Body, &body, RequestLimit) != nil || body == nil {
			return false
		}
		read, err := validatePartiQL(body)
		return err == nil && read
	}
	return false
}
func validate(r Request) error {
	switch r.Operation {
	case "ListTables", "DescribeTable", "GetItem", "BatchGetItem", "Query", "Scan", "PutItem", "UpdateItem", "DeleteItem", "TransactWriteItems", "ExecuteStatement":
	default:
		return ErrInvalid
	}
	var body map[string]json.RawMessage
	if decodeNativeJSON(r.Body, &body, RequestLimit) != nil || body == nil {
		return ErrInvalid
	}
	if r.Operation == "ExecuteStatement" {
		_, err := validatePartiQL(body)
		return err
	}
	return nil
}

type Client struct {
	operation, mu sync.Mutex
	config        connections.DynamoDBConfig
	credentials   aws.Credentials
	http          *http.Client
	root          context.Context
	cancel        context.CancelFunc
	retired       bool
}

func Open(ctx context.Context, config connections.DynamoDBConfig, secret, token string) (*Client, error) {
	if ctx == nil {
		return nil, ErrInvalid
	}
	cfg, e := connections.NormalizeDynamoDBConfig(config)
	if e != nil {
		return nil, e
	}
	if e = connections.ValidateDynamoDBSecrets(secret, token); e != nil {
		return nil, e
	}
	var policy *tls.Config
	if cfg.TLSMode == "verify-full" {
		policy = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: cfg.ServerName}
		if cfg.CAFile != "" {
			f, e := os.Open(cfg.CAFile)
			if e != nil {
				return nil, ErrTLS
			}
			raw, e := io.ReadAll(io.LimitReader(f, (1<<20)+1))
			f.Close()
			if e != nil || len(raw) > 1<<20 {
				return nil, ErrTLS
			}
			pool, e := x509.SystemCertPool()
			if e != nil || pool == nil {
				pool = x509.NewCertPool()
			}
			if !pool.AppendCertsFromPEM(raw) {
				return nil, ErrTLS
			}
			policy.RootCAs = pool
		}
	}
	root, cancel := context.WithCancel(context.Background())
	tr := &http.Transport{Proxy: nil, TLSClientConfig: policy, TLSHandshakeTimeout: time.Duration(cfg.ConnectTimeoutSeconds) * time.Second, DialContext: (&net.Dialer{Timeout: time.Duration(cfg.ConnectTimeoutSeconds) * time.Second}).DialContext, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10}
	c := &Client{config: cfg, credentials: aws.Credentials{AccessKeyID: cfg.AccessKeyID, SecretAccessKey: secret, SessionToken: token, Source: "explicit NyaDB credentials"}, root: root, cancel: cancel, http: &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if _, e = c.Do(ctx, Request{Operation: "ListTables", Body: json.RawMessage(`{"Limit":1}`)}); e != nil {
		c.Close()
		return nil, e
	}
	return c, nil
}
func (c *Client) Alive() bool { c.mu.Lock(); defer c.mu.Unlock(); return !c.retired }
func (c *Client) retire() {
	c.mu.Lock()
	c.retired = true
	c.credentials = aws.Credentials{}
	c.cancel()
	c.mu.Unlock()
}
func (c *Client) Close() {
	c.retire()
	c.operation.Lock()
	defer c.operation.Unlock()
	if c.http != nil {
		c.http.CloseIdleConnections()
		c.http = nil
	}
}
func (c *Client) Do(ctx context.Context, request Request) (Receipt, error) {
	r := request.Clone()
	receipt := Receipt{Request: r}
	if ctx == nil {
		return receipt, ErrInvalid
	}
	if e := validate(r); e != nil {
		return receipt, e
	}
	if !c.operation.TryLock() {
		return receipt, ErrBusy
	}
	defer c.operation.Unlock()
	c.mu.Lock()
	retired, credentials := c.retired, c.credentials
	c.mu.Unlock()
	if retired {
		return receipt, ErrRetired
	}
	if e := ctx.Err(); e != nil {
		return receipt, e
	}
	child, cancel := context.WithTimeout(ctx, time.Duration(c.config.RequestTimeoutSeconds)*time.Second)
	defer cancel()
	stop := context.AfterFunc(c.root, cancel)
	defer stop()
	if e := child.Err(); e != nil {
		return receipt, e
	}
	req, e := http.NewRequestWithContext(child, "POST", c.config.Endpoint+"/", bytes.NewReader(r.Body))
	if e != nil {
		return receipt, ErrInvalid
	}
	req.GetBody = nil // No replay on redirects or transport reconnects.
	req.Header.Set("Content-Type", "application/x-amz-json-1.0")
	req.Header.Set("X-Amz-Target", "DynamoDB_20120810."+r.Operation)
	digest := sha256.Sum256(r.Body)
	if e = v4.NewSigner().SignHTTP(child, credentials, req, hex.EncodeToString(digest[:]), "dynamodb", c.config.Region, time.Now()); e != nil {
		return receipt, ErrInvalid
	}
	interrupted := func(cause error) (Receipt, error) {
		receipt.WriteOutcomeUnknown = !ReadOnly(r)
		c.retire()
		return receipt, &Interrupted{Cause: cause}
	}
	receipt.Submitted = true
	response, e := c.http.Do(req)
	if e != nil {
		if child.Err() != nil {
			return interrupted(child.Err())
		}
		return interrupted(errors.New("DynamoDB transport failed"))
	}
	defer response.Body.Close()
	receipt.Status = response.StatusCode
	receipt.Body, e = io.ReadAll(io.LimitReader(response.Body, ResponseLimit+1))
	if len(receipt.Body) > ResponseLimit {
		receipt.Body = receipt.Body[:ResponseLimit]
		return interrupted(ErrBounds)
	}
	if e != nil {
		return interrupted(errors.New("DynamoDB response interrupted"))
	}
	receipt.ResponseComplete = true
	media, _, e := mime.ParseMediaType(response.Header.Get("Content-Type"))
	var body map[string]json.RawMessage
	if e != nil || (media != "application/x-amz-json-1.0" && media != "application/json") || decodeNativeJSON(receipt.Body, &body, ResponseLimit) != nil || body == nil {
		return interrupted(ErrProtocol)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var code string
		_ = json.Unmarshal(body["__type"], &code)
		if i := strings.LastIndex(code, "#"); i >= 0 {
			code = code[i+1:]
		}
		known := (response.StatusCode == 400 || response.StatusCode == 403) && knownRejection(code, r.Operation)
		if !known && !ReadOnly(r) {
			receipt.WriteOutcomeUnknown = true
			c.retire()
		}
		return receipt, &NativeError{Code: code, Status: response.StatusCode}
	}
	if response.StatusCode != http.StatusOK {
		return interrupted(ErrProtocol)
	}
	if len(body["__type"]) > 0 {
		return interrupted(ErrProtocol)
	}
	// A buffered response can win the transport race after cancellation. Do
	// not publish a cancelled read as current data. Fully observed mutations
	// retain their confirmed response rather than becoming unknown writes.
	if ReadOnly(r) {
		if err := child.Err(); err != nil {
			return interrupted(err)
		}
		if err := c.root.Err(); err != nil {
			return interrupted(err)
		}
	}
	return receipt, nil
}
func knownRejection(code, operation string) bool {
	switch code {
	case "ConditionalCheckFailedException":
		return operation == "PutItem" || operation == "UpdateItem" || operation == "DeleteItem" || operation == "ExecuteStatement"
	case "DuplicateItemException", "DuplicateItem", "ConditionalCheckFailed":
		return operation == "ExecuteStatement"
	case "TransactionCanceledException":
		return operation == "TransactWriteItems"
	case "ValidationException", "ResourceNotFoundException", "AccessDeniedException", "UnrecognizedClientException", "ExpiredTokenException", "InvalidSignatureException", "IncompleteSignatureException", "MissingAuthenticationTokenException":
		return true
	}
	return false
}
