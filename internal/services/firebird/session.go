package firebird

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
)

// Provider is internal until the shared workspace and public editor are accepted.
// Observe receives independent private receipts on workers, never UI access.
type Provider struct {
	Store   *driverstore.Store
	Started func(int) error
	Observe func(string, agentbridge.Receipt)
}
type Session struct {
	scope     string
	profileID int64
	config    connections.FirebirdManagedConfig
	process   *ManagedProcess
	queries   *agentbridge.QueryPool
	observe   func(string, agentbridge.Receipt)
	once      sync.Once
	err       error
}

func (p Provider) OpenManaged(ctx context.Context, profileID int64, config connections.FirebirdManagedConfig, password string) (*Session, error) {
	if profileID <= 0 {
		return nil, connections.ErrInvalid
	}
	c, err := connections.NormalizeFirebirdManagedConfig(config)
	if err != nil {
		return nil, err
	}
	process, err := StartManaged(ctx, p.Store, c, password, p.Started)
	if err != nil {
		return nil, err
	}
	s := &Session{scope: rand.Text(), profileID: profileID, config: c, process: process, observe: p.Observe}
	s.observed("handshake", process.StartupReceipt())
	err = s.withMetadata(ctx, func(child context.Context, original *ManagedSession) error {
		r, e := original.Call(child, "execute_query", map[string]any{"sql": "SELECT RDB$GET_CONTEXT('SYSTEM','ENGINE_VERSION') FROM RDB$DATABASE", "maxRows": 1})
		s.observed("version", r)
		if e != nil {
			return e
		}
		q, e := agentbridge.DecodeQuery(r, DecodeValue)
		if e != nil {
			return e
		}
		if len(q.SQL.Sets) != 1 || len(q.SQL.Sets[0].Rows) != 1 || len(q.SQL.Sets[0].Rows[0]) != 1 || q.SQL.Truncated || q.SQL.Sets[0].Rows[0][0].Kind != contract.Text {
			return contract.ErrUnsupported
		}
		// Admit only releases with the complete native workspace acceptance.
		// Older engines lack catalog fields and/or database identity guarantees.
		switch q.SQL.Sets[0].Rows[0][0].Text {
		case "5.0.0", "5.0.3":
			return nil
		default:
			return contract.ErrUnsupported
		}
	})
	if err == nil {
		s.queries, err = agentbridge.NewQueryPool(process.runtime.Client, map[string]any{}, agentbridge.QueryConfig{
			InitializeSQL: pinAttachment, MaxLeases: 32, MaxRows: 10000, TimeoutSeconds: c.QueryTimeoutSeconds, Split: sqltext.SplitFirebird, Decoder: DecodeValue, RetainUnsentSteps: true, RetainOriginalReceipts: true,
			OpenConnection: func(child context.Context) (*agentbridge.Session, func(), error) {
				original, receipts, e := process.OpenSession(child, false)
				dispatched := false
				for _, r := range receipts {
					s.observed("query-open", r)
					dispatched = dispatched || r.Dispatched
				}
				if e != nil {
					if dispatched {
						e = errors.Join(contract.ErrSQLSessionLost, e)
					}
					return nil, nil, e
				}
				return original.original, func() { _, _ = original.Close() }, nil
			}, ObserveStatement: func(_ string, r agentbridge.Receipt) { s.observed("query", r) },
		})
	}
	if err != nil || ctx.Err() != nil {
		_ = s.Close()
		return nil, errors.Join(err, ctx.Err())
	}
	return s, nil
}
func (s *Session) observed(method string, r agentbridge.Receipt) {
	if s.observe != nil {
		s.observe(method, r.Clone())
	}
}
func (s *Session) ProfileID() int64   { return s.profileID }
func (s *Session) Generation() uint64 { return 1 }
func (s *Session) PID() int           { return s.process.PID() }
func (s *Session) Alive() bool        { return s.process.Alive() }
func (s *Session) Capabilities() contract.Capabilities {
	readable := s.config.Charset == "UTF8" && s.config.DataCharset == "" && s.config.SQLDialect == 3
	return contract.Capabilities{Query: true, Metadata: true, Count: readable, FieldChunks: readable, EditableTables: readable, Export: readable}
}
func (s *Session) Namespace(database string) contract.NamespaceRef {
	if database == "" {
		database = s.config.Database
	}
	return contract.NamespaceRef{ProfileID: s.profileID, Catalog: database}
}
func (s *Session) ReserveQuery(id uint64) (contract.QueryLease, error) {
	if !s.Alive() {
		return nil, contract.ErrRevoked
	}
	q, err := s.queries.ReserveQuery(id)
	if err != nil {
		return nil, err
	}
	return &queryLease{original: q, owner: s}, nil
}
func (s *Session) withMetadata(ctx context.Context, fn func(context.Context, *ManagedSession) error) (err error) {
	original, receipts, err := s.process.OpenSession(ctx, true)
	for _, r := range receipts {
		s.observed("metadata-open", r)
	}
	if err != nil {
		return err
	}
	defer func() {
		r, closeErr := original.Close()
		s.observed("metadata-close", r)
		err = errors.Join(err, managedFailure(closeErr))
	}()
	return fn(ctx, original)
}
func (s *Session) Close() error {
	s.once.Do(func() {
		if s.queries != nil {
			s.queries.Close()
		}
		s.err = s.process.Close()
	})
	return s.err
}

type queryLease struct {
	original contract.QueryLease
	owner    *Session
}

func (q *queryLease) CheckQueryLease() error {
	return q.original.(contract.QueryLeaseStatus).CheckQueryLease()
}
func (q *queryLease) Preconnect(ctx context.Context) error { return q.original.Preconnect(ctx) }
func (q *queryLease) Release()                             { q.original.Release() }
func (q *queryLease) Replace() (contract.QueryLease, error) {
	r, err := q.original.Replace()
	if err != nil {
		return nil, err
	}
	return &queryLease{original: r, owner: q.owner}, nil
}
func (q *queryLease) Execute(ctx context.Context, database, source string) (contract.SQLResult, error) {
	return q.ExecuteStream(ctx, database, source, nil)
}
func (q *queryLease) ExecuteStream(ctx context.Context, database, source string, sink func(int, []contract.Column, []contract.Cell) error) (contract.SQLResult, error) {
	if database != "" && database != q.owner.config.Database {
		return contract.SQLResult{}, connections.ErrInvalid
	}
	result, err := q.original.ExecuteStream(ctx, "", source, sink)
	if len(result.Steps) == 0 {
		return result, err
	}
	return translateQueryEncodingError(result, err)
}

var _ contract.Session = (*Session)(nil)
var _ contract.QueryProvider = (*Session)(nil)
