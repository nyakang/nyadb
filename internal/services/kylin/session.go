// Package kylin binds a Kylin project to the DBX Java agent and pinned JDBC driver.
package kylin

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
)

const MainClass = "com.dbx.agent.kylin.KylinAgent"

type Provider struct{ Store *driverstore.Store }

type Session struct {
	client   *http.Client
	request  atomic.Pointer[http.Request]
	cancel   context.CancelFunc
	id       int64
	project  string
	timeout  int
	runtime  *driverstore.Runtime
	metadata *agentbridge.Session
	queries  *agentbridge.QueryPool
	closed   atomic.Bool
	once     sync.Once
	closeErr error
}

func (p Provider) Open(ctx context.Context, profile connections.Profile, password string) (contract.Session, error) {
	c, err := connections.NormalizeProfile(profile)
	a := c.KylinOptions
	if err != nil || c.Kind != connections.Kylin || ctx == nil || c.ID <= 0 || a.DriverVersion == "" || password == "" || !utf8.ValidString(password) || strings.ContainsRune(password, 0) {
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
	open, cancel := context.WithTimeout(ctx, time.Duration(a.ConnectTimeoutSeconds)*time.Second)
	defer cancel()
	lease, err := p.Store.Acquire(open, string(c.Kind), a.DriverVersion, a.DriverSHA256)
	if err != nil {
		return nil, err
	}
	m := lease.Manifest()
	if m.Runtime != "java" || m.MainClass != MainClass {
		_ = lease.Close()
		return nil, driverstore.ErrPackage
	}
	runtime, err := lease.Start(open, string(c.Kind), agentbridge.Options{})
	if err != nil {
		_ = lease.Close()
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			_ = runtime.Close()
		}
	}()
	host := c.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	params := map[string]any{"host": host, "port": c.Port, "database": c.Database, "username": c.Username, "password": password}
	metadata, _, err := runtime.Client.OpenSession(open, params)
	if err != nil {
		return nil, err
	}
	s := &Session{id: c.ID, project: c.Database, timeout: a.QueryTimeoutSeconds, runtime: runtime, metadata: metadata}
	if err = s.initCatalog(c, password); err != nil {
		return nil, err
	}
	defer func() {
		if !success {
			s.closeCatalog()
		}
	}()
	if _, err = s.Namespaces(open); err != nil {
		return nil, err
	}
	s.queries, err = agentbridge.NewQueryPool(runtime.Client, params, agentbridge.QueryConfig{
		InitializeSQL: "SELECT 1", MaxLeases: 3, MaxRows: 10000, TimeoutSeconds: s.timeout, Split: sqltext.SplitPortable, RetainUnsentSteps: true, SQLFiles: true,
	})
	if err != nil {
		return nil, err
	}
	success = true
	return s, nil
}

func (s *Session) ProfileID() int64   { return s.id }
func (s *Session) Generation() uint64 { return 1 }
func (s *Session) Catalog() string    { return s.project }
func (s *Session) Alive() bool        { return !s.closed.Load() && s.metadata.Alive() }
func (s *Session) Capabilities() contract.Capabilities {
	d, _ := connections.Describe(connections.Kylin)
	return d.Capabilities
}
func (s *Session) Namespace(schema string) contract.NamespaceRef {
	return contract.NamespaceRef{ProfileID: s.id, Catalog: s.project, Schema: schema}
}
func (s *Session) ReserveQuery(id uint64) (contract.QueryLease, error) {
	if !s.Alive() {
		return nil, contract.ErrRevoked
	}
	return s.queries.ReserveQuery(id)
}
func (s *Session) Close() error {
	s.once.Do(func() {
		s.closed.Store(true)
		s.closeCatalog()
		s.queries.Close()
		_, err := s.metadata.Close()
		s.closeErr = errors.Join(err, s.runtime.Close())
	})
	return s.closeErr
}

var _ contract.Session = (*Session)(nil)
var _ contract.QueryProvider = (*Session)(nil)

func (s *Session) closeCatalog() {
	s.request.Store(nil)
	s.cancel()
	s.client.CloseIdleConnections()
}
