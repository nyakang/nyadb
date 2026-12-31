// Package jdbcsession uses one original DBX JDBC plugin process per physical
// connection. The metadata connection is never leased to SQL documents.
package jdbcsession

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
	"github.com/nyakang/nyadb/internal/services/jdbcplugin"
)

// Options contains no credentials. Drivers with explicit USE syntax supply
// UseSQL. Other drivers receive the schema through JDBC setSchema.
type Options struct {
	DefaultSchemaLabel                                        string
	ProfileID                                                 int64
	Kind                                                      connections.Kind
	DriverVersion, DriverSHA256, DriverDirectory, DriverClass string
	ConnectTimeoutSeconds, QueryTimeoutSeconds                int
	ValidSchema                                               func(string) bool
	UseSQL                                                    func(string) string
}

type Session struct {
	id         int64
	store      *driverstore.Store
	options    Options
	ctx        context.Context
	cancel     context.CancelFunc
	metadata   *lease
	mu         sync.Mutex
	connection map[string]any
	queries    map[uint64]*lease
	closeOnce  sync.Once
}

type lease struct {
	namedSchema bool
	s           *Session
	document    uint64
	ctx         context.Context
	cancel      context.CancelFunc
	ops         sync.Mutex
	runtime     atomic.Pointer[driverstore.JDBCPluginRuntime]
	lost        atomic.Bool
	once        sync.Once
}

func Open(ctx context.Context, store *driverstore.Store, a Options, endpoint, username, password string) (*Session, error) {
	if ctx == nil || a.ProfileID <= 0 || a.ValidSchema == nil || a.DriverClass == "" || a.DriverVersion == "" || a.ConnectTimeoutSeconds <= 0 {
		return nil, connections.ErrInvalid
	}
	var err error
	if store == nil {
		if a.DriverDirectory != "" {
			store, err = driverstore.New(a.DriverDirectory)
		} else {
			store, err = driverstore.Default()
		}
		if err != nil {
			return nil, err
		}
	}
	values := map[string]any{"connection_string": endpoint, "connect_timeout_secs": a.ConnectTimeoutSeconds}
	if username != "" || password != "" {
		values["username"], values["password"] = username, password
	}
	s := &Session{id: a.ProfileID, store: store, options: a, queries: map[uint64]*lease{}, connection: values}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.metadata = s.newLease(0)
	if err = s.metadata.Preconnect(ctx); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Session) ProfileID() int64   { return s.id }
func (s *Session) Generation() uint64 { return 1 }
func (s *Session) Capabilities() contract.Capabilities {
	d, _ := connections.Describe(s.options.Kind)
	return d.Capabilities
}
func (s *Session) Alive() bool {
	return s.ctx.Err() == nil && !s.metadata.lost.Load() && s.metadata.runtime.Load().Client.Alive()
}
func (s *Session) Close() error {
	s.closeOnce.Do(func() {
		s.cancel()
		s.mu.Lock()
		leases := []*lease{s.metadata}
		for _, q := range s.queries {
			leases = append(leases, q)
		}
		s.connection = nil
		s.mu.Unlock()
		for _, q := range leases {
			q.Release()
		}
	})
	return nil
}

func (s *Session) newLease(id uint64) *lease {
	ctx, cancel := context.WithCancel(s.ctx)
	return &lease{s: s, document: id, ctx: ctx, cancel: cancel}
}

func (s *Session) ReserveQuery(doc uint64) (contract.QueryLease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.Alive() || doc == 0 || s.queries[doc] != nil {
		return nil, contract.ErrRevoked
	}
	if len(s.queries) >= 3 {
		return nil, contract.ErrSQLSessionLimit
	}
	q := s.newLease(doc)
	s.queries[doc] = q
	return q, nil
}

func (q *lease) CheckQueryLease() error {
	if q.ctx.Err() != nil {
		return contract.ErrRevoked
	}
	if r := q.runtime.Load(); q.lost.Load() || r != nil && !r.Client.Alive() {
		return contract.ErrSQLSessionLost
	}
	return nil
}

func (q *lease) request(ctx context.Context) (context.Context, func()) {
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(q.ctx, cancel)
	return child, func() { stop(); cancel() }
}

func (q *lease) Preconnect(ctx context.Context) error {
	q.ops.Lock()
	defer q.ops.Unlock()
	child, done := q.request(ctx)
	defer done()
	return q.connect(child)
}

func (q *lease) connect(ctx context.Context) error {
	if err := q.CheckQueryLease(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if q.runtime.Load() != nil {
		return nil
	}
	s := q.s
	s.mu.Lock()
	connection := s.connection
	s.mu.Unlock()
	if connection == nil {
		return contract.ErrRevoked
	}
	a := s.options
	bundle, err := s.store.Acquire(ctx, string(a.Kind), a.DriverVersion, a.DriverSHA256)
	if err != nil {
		return err
	}
	m := bundle.Manifest()
	if m.JDBC == nil || m.JDBC.Class != a.DriverClass {
		bundle.Close()
		return driverstore.ErrPackage
	}
	open, cancel := context.WithTimeout(ctx, time.Duration(a.ConnectTimeoutSeconds)*time.Second)
	defer cancel()
	runtime, _, err := bundle.StartJDBCPlugin(open, string(a.Kind), connection, jdbcplugin.Options{}, nil)
	if err != nil {
		bundle.Close()
		q.lost.Store(true)
		return errors.Join(contract.ErrSQLSessionLost, err)
	}
	q.runtime.Store(runtime)
	return nil
}

func (q *lease) Release() {
	q.once.Do(func() {
		q.cancel()
		q.ops.Lock()
		if r := q.runtime.Load(); r != nil {
			_ = r.Close()
		}
		q.ops.Unlock()
		s := q.s
		s.mu.Lock()
		if s.queries[q.document] == q {
			delete(s.queries, q.document)
		}
		s.mu.Unlock()
	})
}

func (q *lease) Replace() (contract.QueryLease, error) {
	q.Release()
	return q.s.ReserveQuery(q.document)
}

var _ contract.QueryProvider = (*Session)(nil)
var _ contract.QueryLeaseStatus = (*lease)(nil)

// Read executes one generated statement on the dedicated metadata connection.
func (s *Session) Read(ctx context.Context, sql string) (*contract.ResultSet, error) {
	q := s.metadata
	q.ops.Lock()
	defer q.ops.Unlock()
	child, done := q.request(ctx)
	defer done()
	if err := q.connect(child); err != nil {
		return nil, err
	}
	set, _, err := q.run(child, "", sql)
	if err != nil {
		return nil, err
	}
	if len(set.Truncation) > 0 {
		return nil, jdbcplugin.ErrLimit
	}
	return set, nil
}

// Metadata calls the original plugin on the metadata connection. The
// caller must validate the returned identities against its original object.
func (s *Session) Metadata(ctx context.Context, method string, params map[string]any) ([]byte, error) {
	switch method {
	case "listSchemas", "listTables", "getColumns":
	default:
		return nil, contract.ErrUnsupported
	}
	q := s.metadata
	q.ops.Lock()
	defer q.ops.Unlock()
	child, done := q.request(ctx)
	defer done()
	if err := q.connect(child); err != nil {
		return nil, err
	}
	r := q.runtime.Load()
	receipt, err := r.Client.Call(child, method, params)
	if !r.Client.Alive() {
		q.lost.Store(true)
		return nil, errors.Join(contract.ErrSQLSessionLost, err)
	}
	if err != nil {
		return nil, err
	}
	if !receipt.ExecutorAcknowledged || receipt.RemoteFailure {
		return nil, jdbcplugin.ErrProtocol
	}
	return receipt.Result, nil
}
