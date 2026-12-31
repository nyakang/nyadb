// Package iris binds InterSystems IRIS sessions to a pinned DBX Java agent and InterSystems JDBC driver.
package iris

import (
	"context"
	"encoding/json"
	"errors"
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

const mainClass = "com.dbx.agent.iris.IrisAgent"

type Provider struct{ Store *driverstore.Store }

type Session struct {
	id             int64
	catalog        string
	timeout        int
	connectTimeout time.Duration
	editMu         sync.Mutex
	editParams     map[string]any
	runtime        *driverstore.Runtime
	metadata       *agentbridge.Session
	queries        *agentbridge.QueryPool
	closed         atomic.Bool
	once           sync.Once
	closeErr       error
}

func (p Provider) OpenManaged(ctx context.Context, id int64, config connections.IRISManagedConfig, password string) (*Session, error) {
	c, err := connections.NormalizeIRISManagedConfig(config)
	if err != nil || ctx == nil || id <= 0 || p.Store == nil {
		return nil, connections.ErrInvalid
	}
	open, cancel := context.WithTimeout(ctx, time.Duration(c.ConnectTimeoutSeconds)*time.Second)
	defer cancel()
	lease, err := p.Store.Acquire(open, "iris", c.DriverVersion, c.DriverSHA256)
	if err != nil {
		return nil, err
	}
	m := lease.Manifest()
	if m.Runtime != "java" || m.MainClass != mainClass {
		_ = lease.Close()
		return nil, driverstore.ErrPackage
	}
	runtime, err := lease.Start(open, "iris", agentbridge.Options{})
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
	s := &Session{id: id, catalog: c.Database, timeout: c.QueryTimeoutSeconds, runtime: runtime, metadata: metadata, connectTimeout: time.Duration(c.ConnectTimeoutSeconds) * time.Second, editParams: params}
	var databases []struct{ Name string }
	if err = s.read(open, "list_databases", map[string]string{}, &databases); err != nil {
		return nil, err
	}
	found := false
	for _, d := range databases {
		found = found || d.Name == c.Database
	}
	if !found {
		return nil, connections.ErrInvalid
	}
	// SET establishes physical affinity for each separate document before
	// user SQL. The metadata session never borrows a document connection.
	s.queries, err = agentbridge.NewQueryPool(runtime.Client, params, agentbridge.QueryConfig{
		InitializeSQL: "SET TRANSACTION ISOLATION LEVEL READ COMMITTED", MaxLeases: 2, MaxRows: 10000,
		TimeoutSeconds: c.QueryTimeoutSeconds, Split: sqltext.SplitPortable, RetainUnsentSteps: true, SQLFiles: true, Decoder: decodeValue,
	})
	if err != nil {
		return nil, err
	}
	success = true
	return s, nil
}
func (s *Session) ProfileID() int64   { return s.id }
func (s *Session) Generation() uint64 { return 1 }
func (s *Session) Catalog() string    { return s.catalog }
func (s *Session) Alive() bool        { return !s.closed.Load() && s.metadata.Alive() }
func (s *Session) Capabilities() contract.Capabilities {
	d, _ := connections.Describe(connections.IRIS)
	return d.Capabilities
}
func (s *Session) Namespace(schema string) contract.NamespaceRef {
	return contract.NamespaceRef{ProfileID: s.id, Catalog: s.catalog, Schema: schema}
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
	if !s.Alive() {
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

var _ contract.Session = (*Session)(nil)
var _ contract.QueryProvider = (*Session)(nil)

// IrisAgent returns the stored %Boolean as 0/1, including for JDBC BIT.
func decodeValue(typ string, raw json.RawMessage) (contract.Cell, error) {
	switch strings.ToUpper(typ) {
	case "BIT", "BOOLEAN":
		v, err := agentbridge.DecodeStandardValue("INTEGER", raw)
		if err != nil || v.Kind != contract.Null && v.Text != "0" && v.Text != "1" {
			return contract.Cell{}, agentbridge.ErrNativeResult
		}
		return v, nil
	}
	return agentbridge.DecodeStandardValue(typ, raw)
}

func (p Provider) Open(ctx context.Context, profile connections.Profile, password string) (contract.Session, error) {
	c, err := connections.IRISProfileManagedConfig(profile)
	if err != nil || ctx == nil || profile.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	if p.Store == nil {
		if dir := profile.IRISOptions.DriverDirectory; dir != "" {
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
