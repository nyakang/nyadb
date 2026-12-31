// Package dremio uses one original DBX JDBC plugin process per physical
// connection. The metadata connection is never leased to SQL documents.
package dremio

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
	"github.com/nyakang/nyadb/internal/services/jdbcplugin"
)

type Provider struct{ Store *driverstore.Store }

type Session struct {
	id         int64
	store      *driverstore.Store
	options    connections.DremioOptions
	ctx        context.Context
	cancel     context.CancelFunc
	metadata   *lease
	mu         sync.Mutex
	connection map[string]any
	queries    map[uint64]*lease
	closeOnce  sync.Once
}

type lease struct {
	s        *Session
	document uint64
	ctx      context.Context
	cancel   context.CancelFunc
	ops      sync.Mutex
	runtime  atomic.Pointer[driverstore.JDBCPluginRuntime]
	lost     atomic.Bool
	once     sync.Once
}

func (p Provider) Open(ctx context.Context, profile connections.Profile, password string) (contract.Session, error) {
	v, err := connections.NormalizeProfile(profile)
	a := v.DremioOptions
	if err != nil || v.ID <= 0 || ctx == nil || v.Kind != connections.Dremio || a.DriverVersion == "" || len(password) > 65536 || !utf8.ValidString(password) || strings.ContainsRune(password, 0) {
		return nil, connections.ErrInvalid
	}
	if p.Store == nil {
		if a.DriverDirectory != "" {
			p.Store, err = driverstore.New(a.DriverDirectory)
		} else {
			p.Store, err = driverstore.Default()
		}
		if err != nil {
			return nil, err
		}
	}
	host := net.JoinHostPort(v.Host, strconv.Itoa(int(v.Port)))
	endpoint := "jdbc:dremio:direct=" + host
	if a.Mode == connections.DremioFlight {
		endpoint = "jdbc:arrow-flight-sql://" + host + "/?useEncryption=false"
	}
	s := &Session{id: v.ID, store: p.Store, options: a, queries: map[uint64]*lease{},
		connection: map[string]any{"connection_string": endpoint, "username": v.Username, "password": password, "connect_timeout_secs": a.ConnectTimeoutSeconds}}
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
	d, _ := connections.Describe(connections.Dremio)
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
	bundle, err := s.store.Acquire(ctx, "dremio", a.DriverVersion, a.DriverSHA256)
	if err != nil {
		return err
	}
	m := bundle.Manifest()
	if m.JDBC == nil || m.JDBC.Class != a.DriverClass() {
		bundle.Close()
		return driverstore.ErrPackage
	}
	open, cancel := context.WithTimeout(ctx, time.Duration(a.ConnectTimeoutSeconds)*time.Second)
	defer cancel()
	runtime, _, err := bundle.StartJDBCPlugin(open, "dremio", connection, jdbcplugin.Options{}, nil)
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
