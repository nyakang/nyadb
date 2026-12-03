package dynamodb

import (
	"context"
	"errors"
	"sync"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type queryLease struct {
	lifecycle      sync.Mutex
	s              *Session
	document       uint64
	ops, mu        sync.Mutex
	ctx            context.Context
	cancel         context.CancelFunc
	client         *Client // owned under ops
	released, lost bool
	unknown        *queryRecovery
	preconnectDone chan struct{} // protected by mu; closes after the original probe releases ops
}
type queryLost struct{ cause error }

func (e *queryLost) Error() string {
	return "DynamoDB document connection lost; recover explicitly without replay"
}
func (e *queryLost) Unwrap() error        { return e.cause }
func (e *queryLost) Is(target error) bool { return target == contract.ErrSQLSessionLost }

func (s *Session) ReserveQuery(document uint64) (contract.QueryLease, error) {
	return s.reserveQuery(document)
}

func (s *Session) reserveQuery(document uint64) (contract.QueryLease, error) {
	return s.reserveQueryRecovery(document, nil)
}
func (s *Session) reserveQueryRecovery(document uint64, original *queryRecovery) (contract.QueryLease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, contract.ErrRevoked
	}
	if document == 0 {
		return nil, ErrInvalid
	}
	if len(s.leases) >= 32 {
		return nil, contract.ErrSQLSessionLimit
	}
	for l := range s.leases {
		if l.document == document {
			return nil, ErrInvalid
		}
	}
	ctx, cancel := context.WithCancel(s.ctx)
	l := &queryLease{s: s, document: document, ctx: ctx, cancel: cancel, unknown: original}
	s.leases[l] = true
	return l, nil
}
func (l *queryLease) CheckQueryLease() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released || !l.s.Alive() {
		return contract.ErrRevoked
	}
	if l.lost {
		return contract.ErrSQLSessionLost
	}
	return nil
}
func (l *queryLease) settle() *queryRecovery {
	l.mu.Lock()
	l.released = true
	l.cancel()
	l.mu.Unlock()
	l.ops.Lock()
	if l.client != nil {
		l.client.Close()
		l.client = nil
	}
	original := l.unknown
	l.unknown = nil
	l.ops.Unlock()
	l.s.mu.Lock()
	delete(l.s.leases, l)
	l.s.mu.Unlock()
	return original
}
func (l *queryLease) Release() {
	l.lifecycle.Lock()
	defer l.lifecycle.Unlock()
	l.settle()
}
func (l *queryLease) Replace() (contract.QueryLease, error) {
	l.lifecycle.Lock()
	defer l.lifecycle.Unlock()
	l.mu.Lock()
	released := l.released
	l.mu.Unlock()
	if released {
		return nil, contract.ErrRevoked
	}
	original := l.settle()
	return l.s.reserveQueryRecovery(l.document, original)
}
func (l *queryLease) request(ctx context.Context) (context.Context, func(), error) {
	if err := l.CheckQueryLease(); err != nil {
		return nil, nil, err
	}
	child, done, err := l.s.request(ctx)
	if err != nil {
		return nil, nil, err
	}
	child, cancel := context.WithCancel(child)
	stop := context.AfterFunc(l.ctx, cancel)
	if l.ctx.Err() != nil {
		stop()
		cancel()
		done()
		return nil, nil, contract.ErrRevoked
	}
	return child, func() { stop(); cancel(); done() }, nil
}
func (l *queryLease) lostError(err error) error {
	if errors.Is(err, ErrRetired) || errors.Is(err, contract.ErrRevoked) || l.client != nil && !l.client.Alive() {
		l.mu.Lock()
		l.lost = true
		l.mu.Unlock()
		return &queryLost{cause: err}
	}
	return err
}
func (l *queryLease) connect(ctx context.Context) error {
	if l.client != nil {
		return nil
	}
	c, err := l.s.open(ctx)
	if err != nil {
		return l.lostError(err)
	}
	l.client = c
	return nil
}

// An explicit execution may arrive while the same lease is still preconnecting.
// Wait only for that captured probe; concurrent executions remain rejected.
func (l *queryLease) executionLock(ctx context.Context) error {
	if ctx == nil {
		return ErrInvalid
	}
	if l.ops.TryLock() {
		return nil
	}
	l.mu.Lock()
	preparing := l.preconnectDone
	l.mu.Unlock()
	if preparing != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-l.ctx.Done():
			return contract.ErrRevoked
		case <-preparing:
		}
	}
	if !l.ops.TryLock() {
		return ErrBusy
	}
	return nil
}

func (l *queryLease) Preconnect(ctx context.Context) error {
	l.mu.Lock()
	if l.preconnectDone != nil {
		l.mu.Unlock()
		return ErrBusy
	}
	ready := make(chan struct{})
	l.preconnectDone = ready
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.preconnectDone = nil
		close(ready)
		l.mu.Unlock()
	}()
	if !l.ops.TryLock() {
		return ErrBusy
	}
	defer l.ops.Unlock()
	ctx, done, err := l.request(ctx)
	if err != nil {
		return err
	}
	defer done()
	return l.connect(ctx)
}

// QueryLanguage is captured by the original session and never follows profile edits.
func (l *queryLease) QueryLanguage() string { return "dynamodb" }
