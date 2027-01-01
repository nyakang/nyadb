package dbruntime

import (
	"context"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"io"
	"sync/atomic"
)

func (s *session) require(enabled bool, id int64) error {
	if !s.alive() {
		return contract.ErrRevoked
	}
	if id != s.id {
		return connections.ErrInvalid
	}
	if !enabled {
		return contract.ErrUnsupported
	}
	return nil
}
func (s *session) Namespaces(ctx context.Context) ([]contract.Namespace, error) {
	if e := s.require(s.Capabilities().Metadata, s.id); e != nil {
		return nil, e
	}
	p, e := contract.Require[contract.MetadataProvider](s.raw)
	if e != nil {
		return nil, e
	}
	return p.Namespaces(ctx)
}
func (s *session) Browse(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	if e := s.require(s.Capabilities().Metadata, n.ProfileID); e != nil {
		return nil, e
	}
	p, e := contract.Require[contract.MetadataProvider](s.raw)
	if e != nil {
		return nil, e
	}
	return p.Browse(ctx, n)
}
func (s *session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if e := s.require(s.Capabilities().Metadata, o.ProfileID); e != nil {
		return nil, e
	}
	p, e := contract.Require[contract.MetadataProvider](s.raw)
	if e != nil {
		return nil, e
	}
	return p.TableMetadata(ctx, o)
}
func (s *session) Namespace(name string) contract.NamespaceRef {
	p, e := contract.Require[interface {
		Namespace(string) contract.NamespaceRef
	}](s.raw)
	if e != nil || !s.alive() {
		return contract.NamespaceRef{ProfileID: s.id}
	}
	return p.Namespace(name)
}
func (s *session) ReserveQuery(doc uint64) (contract.QueryLease, error) {
	if e := s.require(s.Capabilities().Query, s.id); e != nil {
		return nil, e
	}
	if doc == 0 {
		return nil, connections.ErrInvalid
	}
	p, e := contract.Require[contract.QueryProvider](s.raw)
	if e != nil {
		return nil, e
	}
	l, e := p.ReserveQuery(doc)
	if e != nil {
		return nil, e
	}
	return &queryLease{session: s, doc: doc, raw: l}, nil
}

type queryLease struct {
	session  *session
	doc      uint64
	raw      contract.QueryLease
	released atomic.Bool
}

func (l *queryLease) CheckQueryLease() error {
	if l.released.Load() {
		return contract.ErrRevoked
	}
	if e := l.session.require(l.session.Capabilities().Query, l.session.id); e != nil {
		return e
	}
	if status, ok := l.raw.(contract.QueryLeaseStatus); ok {
		return status.CheckQueryLease()
	}
	return nil
}

func (l *queryLease) Preconnect(ctx context.Context) error {
	if e := l.session.require(l.session.Capabilities().Query, l.session.id); e != nil {
		return e
	}
	return l.raw.Preconnect(ctx)
}
func (l *queryLease) Execute(ctx context.Context, ns, sql string) (contract.SQLResult, error) {
	if e := l.session.require(l.session.Capabilities().Query, l.session.id); e != nil {
		return contract.SQLResult{}, e
	}
	return l.raw.Execute(ctx, ns, sql)
}
func (l *queryLease) ExecuteStream(ctx context.Context, ns, sql string, sink func(int, []contract.Column, []contract.Cell) error) (contract.SQLResult, error) {
	if e := l.session.require(l.session.Capabilities().Query, l.session.id); e != nil {
		return contract.SQLResult{}, e
	}
	return l.raw.ExecuteStream(ctx, ns, sql, sink)
}
func (l *queryLease) Release() { l.released.Store(true); l.raw.Release() }
func (l *queryLease) Replace() (contract.QueryLease, error) {
	if e := l.session.require(l.session.Capabilities().Query, l.session.id); e != nil {
		return nil, e
	}
	raw, e := l.raw.Replace()
	if e != nil {
		return nil, e
	}
	l.released.Store(true)
	return &queryLease{session: l.session, doc: l.doc, raw: raw}, nil
}

func (l *queryLease) SupportsFiles() bool { _, ok := l.raw.(contract.QueryFileLease); return ok }
func (l *queryLease) ExecuteFile(ctx context.Context, ns string, r io.Reader) (contract.SQLResult, error) {
	if e := l.session.require(l.session.Capabilities().Query, l.session.id); e != nil {
		return contract.SQLResult{}, e
	}
	file, ok := l.raw.(contract.QueryFileLease)
	if !ok {
		return contract.SQLResult{}, contract.ErrUnsupported
	}
	return file.ExecuteFile(ctx, ns, r)
}

func (l *queryLease) SupportsQueryRecovery() bool {
	_, ok := l.raw.(contract.QueryRecoveryLease)
	return ok
}
func (l *queryLease) RestoreQueryRecovery(evidence contract.QueryRecoveryEvidence) error {
	if l.released.Load() {
		return contract.ErrRevoked
	}
	if e := l.session.require(l.session.Capabilities().Query, l.session.id); e != nil {
		return e
	}
	if evidence == nil || evidence.QueryRecoveryScope().ProfileID != l.session.id || evidence.QueryRecoveryDocument() != l.doc {
		return connections.ErrInvalid
	}
	provider, ok := l.raw.(contract.QueryRecoveryLease)
	if !ok {
		return contract.ErrUnsupported
	}
	return provider.RestoreQueryRecovery(evidence)
}

func (l *queryLease) QueryLanguage() string {
	if p, ok := l.raw.(contract.QueryLanguageLease); ok {
		return p.QueryLanguage()
	}
	return ""
}

func (l *queryLease) ExplainIsolated(ctx context.Context, schema, source string) (contract.SQLResult, error) {
	if err := l.CheckQueryLease(); err != nil {
		return contract.SQLResult{}, err
	}
	if !l.session.Capabilities().Explain {
		return contract.SQLResult{}, contract.ErrUnsupported
	}
	provider, err := contract.Require[contract.IsolatedExplainProvider](l.session.raw)
	if err != nil {
		return contract.SQLResult{}, err
	}
	result, err := provider.ExplainIsolated(ctx, schema, source)
	if e := l.CheckQueryLease(); e != nil && err == nil {
		return contract.SQLResult{}, e
	}
	return result, err
}
