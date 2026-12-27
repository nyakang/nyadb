package iotdb

import (
	"context"
	"sync"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// dataLease reserves one immutable IoTDB device document. It performs no I/O
// during reservation. Reads remain stateless and are executed by the session
// runtime with the original qualified object supplied by each request.
type dataLease struct {
	session *Session
	object  contract.ObjectRef
	ctx     context.Context
	cancel  context.CancelFunc
	once    sync.Once
}

func (s *Session) ReserveDataDocument(o contract.ObjectRef) (contract.DataDocumentLease, error) {
	if err := s.checkObject(o); err != nil {
		return nil, err
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return nil, contract.ErrRevoked
	}
	ctx, cancel := context.WithCancel(s.ctx)
	return &dataLease{session: s, object: o, ctx: ctx, cancel: cancel}, nil
}

func (l *dataLease) Runtime() contract.DataRuntime {
	r := l.session.DataRuntime()
	r.ReserveDocument = nil
	return r
}

func (l *dataLease) Close() error {
	l.once.Do(l.cancel)
	return nil
}
