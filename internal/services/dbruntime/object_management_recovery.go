package dbruntime

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

type objectManagementRecovery struct {
	manager    *Manager
	object     contract.ObjectRef
	kind       connections.Kind
	generation uint64
	raw        contract.ObjectManagementRecoveryEvidence
}

func (e *objectManagementRecovery) Object() contract.ObjectRef { return e.object }

func (s *session) RecoverObjectManagement(evidence contract.ObjectManagementRecoveryEvidence) (contract.ObjectManagementVerificationLease, error) {
	e, ok := evidence.(*objectManagementRecovery)
	if !ok || e == nil || e.manager != s.manager || e.object.ProfileID != s.id || e.kind != s.kind || e.generation == 0 || e.generation > s.generation || e.raw == nil || e.raw.Object() != e.object {
		return nil, contract.ErrRevoked
	}
	if err := s.require(s.Capabilities().Metadata, e.object.ProfileID); err != nil {
		return nil, err
	}
	p, err := contract.Require[contract.ObjectManagementRecoveryProvider](s.raw)
	if err != nil {
		return nil, err
	}
	raw, err := p.RecoverObjectManagement(e.raw)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, contract.ErrUnsupported
	}
	if raw.Object() != e.object || raw.Generation() == 0 {
		return nil, errors.Join(contract.ErrRevoked, raw.Close())
	}
	if err = s.require(s.Capabilities().Metadata, e.object.ProfileID); err != nil {
		return nil, errors.Join(err, raw.Close())
	}
	return &objectManagementVerifier{session: s, raw: raw, object: e.object, rawGeneration: raw.Generation()}, nil
}

type objectManagementVerifier struct {
	session       *session
	raw           contract.ObjectManagementVerificationLease
	object        contract.ObjectRef
	rawGeneration uint64
	closed        atomic.Bool
	closeOnce     sync.Once
	closeErr      error
}

func (v *objectManagementVerifier) Object() contract.ObjectRef { return v.object }
func (v *objectManagementVerifier) Generation() uint64         { return v.session.generation }
func (v *objectManagementVerifier) check() error {
	if v.closed.Load() {
		return contract.ErrRevoked
	}
	return v.session.require(v.session.Capabilities().Metadata, v.object.ProfileID)
}
func (v *objectManagementVerifier) Verify(ctx context.Context) (contract.ObjectManagementVerification, error) {
	if e := v.check(); e != nil {
		return contract.ObjectManagementVerification{}, e
	}
	r, e := v.raw.Verify(ctx)
	if post := v.check(); post != nil {
		return contract.ObjectManagementVerification{}, errors.Join(e, post)
	}
	if r.Generation != v.rawGeneration || r.Snapshot.Object != v.object {
		return contract.ObjectManagementVerification{}, errors.Join(e, contract.ErrRevoked)
	}
	r = r.Clone()
	r.Generation = v.Generation()
	return r, e
}
func (v *objectManagementVerifier) Close() error {
	v.closeOnce.Do(func() { v.closed.Store(true); v.closeErr = v.raw.Close() })
	return v.closeErr
}

var _ contract.ObjectManagementRecoveryProvider = (*session)(nil)
var _ contract.ObjectManagementVerificationLease = (*objectManagementVerifier)(nil)
