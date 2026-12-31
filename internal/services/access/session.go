// Package access binds a local Access file to a pinned DBX UCanAccess agent.
package access

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
)

const mainClass = "com.dbx.agent.access.AccessAgent"

type Provider struct{ Store *driverstore.Store }

type Session struct {
	id             int64
	path           string
	timeout        int
	connectTimeout time.Duration
	editMu         sync.Mutex
	editParams     map[string]any
	file           os.FileInfo
	runtime        *driverstore.Runtime
	metadata       *agentbridge.Session
	queries        *agentbridge.QueryPool
	closed         atomic.Bool
	once           sync.Once
	closeErr       error
}

// UCanAccess caches a file in its JVM. Separate agents must not flush
// independent cached copies of the same physical database.
var files = struct {
	sync.Mutex
	active map[*Session]struct{}
}{active: make(map[*Session]struct{})}

func (s *Session) claimFile() bool {
	files.Lock()
	defer files.Unlock()
	for other := range files.active {
		if other.path == s.path || os.SameFile(other.file, s.file) {
			return false
		}
	}
	files.active[s] = struct{}{}
	return true
}

func (s *Session) releaseFile() {
	files.Lock()
	delete(files.active, s)
	files.Unlock()
}

func (p Provider) OpenManaged(ctx context.Context, id int64, config connections.AccessManagedConfig, password string) (*Session, error) {
	c, err := connections.NormalizeAccessManagedConfig(config)
	if err != nil || id <= 0 || ctx == nil || p.Store == nil {
		return nil, connections.ErrInvalid
	}
	// DBX creates V2010 files at missing paths. Check before acquiring the
	// package, immediately before connection, and on every new document.
	file, err := os.Lstat(c.Path)
	if err != nil || !file.Mode().IsRegular() || file.Size() == 0 {
		return nil, connections.ErrInvalid
	}
	s := &Session{id: id, path: c.Path, file: file, timeout: c.QueryTimeoutSeconds}
	if !s.claimFile() {
		return nil, driverstore.ErrBusy
	}
	ready := false
	defer func() {
		if !ready {
			if s.runtime != nil {
				_ = s.runtime.Close()
			}
			s.releaseFile()
		}
	}()
	open, cancel := context.WithTimeout(ctx, time.Duration(c.ConnectTimeoutSeconds)*time.Second)
	defer cancel()
	lease, err := p.Store.Acquire(open, "access", c.DriverVersion, c.DriverSHA256)
	if err != nil {
		return nil, err
	}
	m := lease.Manifest()
	if m.Runtime != "java" || m.MainClass != mainClass {
		_ = lease.Close()
		return nil, driverstore.ErrPackage
	}
	s.runtime, err = lease.Start(open, "access", agentbridge.Options{})
	if err != nil {
		_ = lease.Close()
		return nil, err
	}
	if !s.sameFile() {
		return nil, contract.ErrRevoked
	}
	params := map[string]any{"host": c.Path, "database": c.Path, "port": 0, "username": c.Username, "password": password}
	s.connectTimeout = time.Duration(c.ConnectTimeoutSeconds) * time.Second
	s.editParams = params
	s.metadata, _, err = s.runtime.Client.OpenSession(open, params)
	if err != nil {
		return nil, err
	}
	if _, err = s.Namespaces(open); err != nil {
		return nil, err
	}
	s.queries, err = agentbridge.NewQueryPool(s.runtime.Client, params, agentbridge.QueryConfig{
		// Pin one physical connection per document in the original JDBC pool.
		InitializeSQL: "SET SCHEMA PUBLIC", MaxLeases: 3, MaxRows: 10000, TimeoutSeconds: c.QueryTimeoutSeconds,
		RetainUnsentSteps: true, Split: splitSQL,
		AcquireConnection: func(context.Context) (func(), error) {
			if !s.Alive() || !s.sameFile() {
				return nil, contract.ErrRevoked
			}
			return func() {}, nil
		},
	})
	if err != nil {
		return nil, err
	}
	ready = true
	return s, nil
}

func (s *Session) sameFile() bool {
	f, err := os.Lstat(s.path)
	return err == nil && f.Mode().IsRegular() && os.SameFile(s.file, f)
}
func (s *Session) ProfileID() int64   { return s.id }
func (s *Session) Generation() uint64 { return 1 }
func (s *Session) Catalog() string    { return filepath.Base(s.path) }
func (s *Session) Namespace(database string) contract.NamespaceRef {
	if database == "" {
		database = s.Catalog()
	}
	return contract.NamespaceRef{ProfileID: s.id, Catalog: database}
}
func (s *Session) Alive() bool { return !s.closed.Load() && s.metadata.Alive() }
func (s *Session) Capabilities() contract.Capabilities {
	desc, _ := connections.Describe(connections.Access)
	return desc.Capabilities
}
func (s *Session) Close() error {
	s.once.Do(func() {
		defer s.releaseFile()
		s.closed.Store(true)
		s.editMu.Lock()
		s.editParams = nil
		s.editMu.Unlock()
		s.queries.Close()
		_, err := s.metadata.Close()
		s.closeErr = errors.Join(err, s.runtime.Close())
	})
	return s.closeErr
}

func (s *Session) read(ctx context.Context, method string, params map[string]string, target any) error {
	if !s.Alive() || !s.sameFile() {
		return contract.ErrRevoked
	}
	r, err := s.metadata.Call(ctx, method, params)
	if err != nil {
		return err
	}
	if !r.ExecutorAcknowledged || len(r.Result) > 8<<20 || string(r.Result) == "null" || json.Unmarshal(r.Result, target) != nil {
		return agentbridge.ErrProtocol
	}
	return nil
}

func (s *Session) ReserveQuery(id uint64) (contract.QueryLease, error) {
	if !s.Alive() {
		return nil, contract.ErrRevoked
	}
	q, err := s.queries.ReserveQuery(id)
	if err != nil {
		return nil, err
	}
	return &queryLease{QueryLease: q, owner: s}, nil
}

type queryLease struct {
	contract.QueryLease
	owner *Session
}

func (l *queryLease) ExecuteFile(ctx context.Context, namespace string, reader io.Reader) (contract.SQLResult, error) {
	return agentbridge.ExecuteSQLFile(ctx, l, namespace, reader)
}

func (q *queryLease) CheckQueryLease() error {
	if !q.owner.Alive() {
		return contract.ErrRevoked
	}
	return q.QueryLease.(contract.QueryLeaseStatus).CheckQueryLease()
}
func (q *queryLease) Execute(ctx context.Context, db, sql string) (contract.SQLResult, error) {
	return q.ExecuteStream(ctx, db, sql, nil)
}
func (q *queryLease) ExecuteStream(ctx context.Context, db, sql string, sink func(int, []contract.Column, []contract.Cell) error) (contract.SQLResult, error) {
	if db != "" && db != q.owner.Catalog() {
		return contract.SQLResult{}, connections.ErrInvalid
	}
	if !q.owner.Alive() || !q.owner.sameFile() {
		return contract.SQLResult{}, contract.ErrRevoked
	}
	return q.QueryLease.ExecuteStream(ctx, "", sql, sink)
}
func (q *queryLease) Replace() (contract.QueryLease, error) {
	next, err := q.QueryLease.Replace()
	if err != nil {
		return nil, err
	}
	return &queryLease{QueryLease: next, owner: q.owner}, nil
}

// Access uses bracket-delimited names and doubled quotes. Reuse the lexer
// only. GO is not an Access batch delimiter.
func splitSQL(source string) ([]string, error) {
	tokens, err := sqltext.SQLServerTokens(source)
	if err != nil {
		return nil, connections.ErrInvalid
	}
	var out []string
	start, code := 0, false
	for _, t := range tokens {
		if t.Comment {
			continue
		}
		if t.Text != ";" {
			code = true
			continue
		}
		if code {
			out = append(out, strings.TrimSpace(source[start:t.Start]))
		}
		start, code = t.End, false
	}
	if code {
		out = append(out, strings.TrimSpace(source[start:]))
	}
	return out, nil
}

var _ contract.Session = (*Session)(nil)
var _ contract.QueryProvider = (*Session)(nil)

func (p Provider) Open(ctx context.Context, profile connections.Profile, password string) (contract.Session, error) {
	c, err := connections.AccessProfileManagedConfig(profile)
	if err != nil || ctx == nil || profile.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	if p.Store == nil {
		if dir := profile.AccessOptions.DriverDirectory; dir != "" {
			p.Store, err = driverstore.New(dir)
		} else {
			p.Store, err = driverstore.Default()
		}
		if err != nil {
			return nil, err
		}
	}
	s, err := p.OpenManaged(ctx, profile.ID, c, password)
	if err != nil {
		return nil, err
	}
	return s, nil
}
