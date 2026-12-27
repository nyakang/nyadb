// Package turso implements the DBX-compatible libSQL HTTP pipeline for Turso.
// It keeps the bearer token and HTTP session private while exposing neutral
// query, metadata and data-document contracts.
package turso

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/connections"
)

type Session struct {
	mu      sync.Mutex
	profile connections.Profile
	token   string
	client  *http.Client
	base    string
	api     string
	ctx     context.Context
	cancel  context.CancelFunc
	closed  bool
	active  sync.WaitGroup
}

type pipelineResponse struct {
	Baton   string           `json:"baton"`
	Results []pipelineResult `json:"results"`
}
type pipelineResult struct {
	Type     string            `json:"type"`
	Response *pipelineEnvelope `json:"response,omitempty"`
	Error    *pipelineError    `json:"error,omitempty"`
}
type pipelineEnvelope struct {
	Type   string             `json:"type"`
	Result *pipelineResultSet `json:"result,omitempty"`
}
type pipelineResultSet struct {
	Cols             []pipelineColumn  `json:"cols"`
	Rows             [][]pipelineValue `json:"rows"`
	AffectedRowCount int64             `json:"affected_row_count"`
}
type pipelineColumn struct {
	Name     string `json:"name"`
	DeclType string `json:"decltype"`
}
type pipelineValue struct {
	Type   string          `json:"type"`
	Value  json.RawMessage `json:"value"`
	Base64 string          `json:"base64"`
}
type pipelineError struct {
	Message string `json:"message"`
}

func OpenSession(ctx context.Context, p connections.Profile, token string) (contract.Session, error) {
	if ctx == nil {
		return nil, connections.ErrInvalid
	}
	p, err := connections.NormalizeProfile(p)
	if err != nil || p.Kind != connections.Turso || p.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	scheme := "http"
	if p.TLSMode != "disable" {
		scheme = "https"
	}
	root, cancel := context.WithCancel(context.Background())
	dialer := &net.Dialer{Timeout: time.Duration(p.TursoOptions.ConnectTimeoutSeconds) * time.Second}
	transport := &http.Transport{DialContext: dialer.DialContext, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: p.TLSMode == "require"}}
	s := &Session{profile: p, token: token, client: &http.Client{Transport: transport}, base: scheme + "://" + net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))), api: p.TursoOptions.APIPath, ctx: root, cancel: cancel}
	set, err := s.sql(ctx, "SELECT 1")
	if err != nil || len(set.Rows) != 1 || len(set.Rows[0]) != 1 || set.Rows[0][0].Type != "integer" {
		_ = s.Close()
		if err == nil {
			err = errors.New("Turso handshake returned an incomplete result")
		}
		return nil, safeError(err)
	}
	return s, nil
}

func (s *Session) ProfileID() int64   { return s.profile.ID }
func (s *Session) Generation() uint64 { return 1 }
func (s *Session) Catalog() string    { return "main" }
func (s *Session) Namespace(name string) contract.NamespaceRef {
	return contract.NamespaceRef{ProfileID: s.ProfileID(), Catalog: name}
}
func (s *Session) Alive() bool { s.mu.Lock(); defer s.mu.Unlock(); return !s.closed }
func (s *Session) Capabilities() contract.Capabilities {
	d, _ := connections.Describe(connections.Turso)
	return d.Capabilities
}

func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.cancel()
	s.mu.Unlock()
	s.active.Wait()
	s.mu.Lock()
	s.token = ""
	s.mu.Unlock()
	if t, ok := s.client.Transport.(*http.Transport); ok {
		t.CloseIdleConnections()
	}
	return nil
}

func (s *Session) request(ctx context.Context) (context.Context, func(), error) {
	if ctx == nil {
		return nil, nil, connections.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, nil, contract.ErrRevoked
	}
	s.active.Add(1)
	s.mu.Unlock()
	child, cancel := context.WithTimeout(ctx, time.Duration(s.profile.TursoOptions.QueryTimeoutSeconds)*time.Second)
	stop := context.AfterFunc(s.ctx, cancel)
	return child, func() { stop(); cancel(); s.active.Done() }, nil
}

func (s *Session) sql(ctx context.Context, source string) (*pipelineResultSet, error) {
	child, done, err := s.request(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	body, _ := json.Marshal(map[string]any{"requests": []any{map[string]any{"type": "execute", "stmt": map[string]string{"sql": source}}}})
	req, err := http.NewRequestWithContext(child, http.MethodPost, s.base+s.api, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token := s.getToken(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, safeError(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Turso pipeline failed (%s): %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	var out pipelineResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if len(out.Results) != 1 {
		return nil, errors.New("Turso returned no result")
	}
	r := out.Results[0]
	if r.Error != nil {
		return nil, fmt.Errorf("Turso error: %s", r.Error.Message)
	}
	if r.Response == nil || r.Response.Result == nil {
		return &pipelineResultSet{}, nil
	}
	return r.Response.Result, nil
}

func (s *Session) getToken() string { s.mu.Lock(); defer s.mu.Unlock(); return s.token }
func safeError(err error) error {
	if err == nil {
		return nil
	}
	for _, known := range []error{contract.ErrRevoked, connections.ErrInvalid, context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, known) {
			return known
		}
	}
	return err
}

func valueCell(v pipelineValue) contract.Cell {
	if v.Type == "null" || len(v.Value) == 0 || string(v.Value) == "null" {
		return contract.Cell{Kind: contract.Null}
	}
	switch strings.ToLower(v.Type) {
	case "integer":
		return contract.Cell{Kind: contract.Integer, Text: strings.Trim(string(v.Value), `"`)}
	case "float":
		return contract.Cell{Kind: contract.Floating, Text: strings.Trim(string(v.Value), `"`)}
	case "blob":
		return contract.Cell{Kind: contract.Binary, Bytes: []byte(v.Base64)}
	default:
		var text string
		if json.Unmarshal(v.Value, &text) == nil {
			return contract.Cell{Kind: contract.Text, Text: text}
		}
		return contract.Cell{Kind: contract.Text, Text: string(v.Value)}
	}
}

func resultColumns(set *pipelineResultSet) []contract.Column {
	out := make([]contract.Column, len(set.Cols))
	for i, c := range set.Cols {
		out[i] = contract.Column{Name: c.Name, DatabaseType: c.DeclType}
	}
	return out
}
func resultRows(set *pipelineResultSet) [][]contract.Cell {
	out := make([][]contract.Cell, len(set.Rows))
	for i, row := range set.Rows {
		out[i] = make([]contract.Cell, len(row))
		for j, v := range row {
			out[i][j] = valueCell(v)
		}
	}
	return out
}

type queryLease struct {
	session  *Session
	mu       sync.Mutex
	ctx      context.Context
	cancel   context.CancelFunc
	released bool
	ops      sync.Mutex
}

func (s *Session) ReserveQuery(doc uint64) (contract.QueryLease, error) {
	if doc == 0 || !s.Alive() {
		return nil, connections.ErrInvalid
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &queryLease{session: s, ctx: ctx, cancel: cancel}, nil
}
func (l *queryLease) CheckQueryLease() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released || !l.session.Alive() {
		return contract.ErrRevoked
	}
	return nil
}
func (l *queryLease) admission(ctx context.Context) (context.Context, func(), error) {
	if err := l.CheckQueryLease(); err != nil {
		return nil, nil, err
	}
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(l.ctx, cancel)
	return child, func() { stop(); cancel() }, nil
}
func (l *queryLease) Preconnect(ctx context.Context) error {
	child, done, err := l.admission(ctx)
	if err != nil {
		return err
	}
	defer done()
	_, err = l.session.sql(child, "SELECT 1")
	return err
}
func (l *queryLease) Execute(ctx context.Context, db, source string) (contract.SQLResult, error) {
	return l.ExecuteStream(ctx, db, source, nil)
}
func (l *queryLease) ExecuteStream(ctx context.Context, db, source string, sink func(int, []contract.Column, []contract.Cell) error) (out contract.SQLResult, err error) {
	if db != "" && db != "main" {
		return out, connections.ErrInvalid
	}
	l.ops.Lock()
	defer l.ops.Unlock()
	child, done, err := l.admission(ctx)
	if err != nil {
		return out, err
	}
	defer done()
	parts, err := sqltext.SplitPortable(source)
	if err != nil {
		return out, err
	}
	if len(parts) == 0 {
		return out, nil
	}
	start := time.Now()
	for i, statement := range parts {
		set, e := l.session.sql(child, statement)
		if e != nil {
			return out, e
		}
		r := contract.ResultSet{Columns: resultColumns(set), Rows: resultRows(set), AffectedRows: set.AffectedRowCount}
		if sink != nil {
			for _, row := range r.Rows {
				if e := sink(i, r.Columns, row); e != nil {
					return out, e
				}
			}
		}
		out.Sets = append(out.Sets, r)
	}
	out.Duration = time.Since(start)
	out.SetLegacyView()
	return out, nil
}
func (l *queryLease) Replace() (contract.QueryLease, error) {
	l.Release()
	return l.session.ReserveQuery(1)
}
func (l *queryLease) Release() {
	l.mu.Lock()
	if l.released {
		l.mu.Unlock()
		return
	}
	l.released = true
	l.cancel()
	l.mu.Unlock()
}

func quoteIdentifier(v string) string                    { return `"` + strings.ReplaceAll(v, `"`, `""`) + `"` }
func splitRows(set *pipelineResultSet) [][]contract.Cell { return resultRows(set) }
func columnNames(set *pipelineResultSet) []string {
	out := make([]string, len(set.Cols))
	for i, c := range set.Cols {
		out[i] = c.Name
	}
	return out
}
func sortedColumns(cols []string) []string {
	out := append([]string(nil), cols...)
	sort.Strings(out)
	return out
}

var _ contract.Session = (*Session)(nil)
var _ contract.QueryProvider = (*Session)(nil)
