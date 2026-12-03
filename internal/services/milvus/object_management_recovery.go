package milvus

import (
	"context"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type objectManagementRecovery struct {
	object  contract.ObjectRef
	binding string
	preview contract.ObjectManagementPreview
}

func (e *objectManagementRecovery) Object() contract.ObjectRef { return e.object }

// The returned type exposes no preparation or mutation methods. Its private
// lease participates in the original session cancellation/close accounting.
type objectManagementVerifier struct {
	lease   *objectManagementLease
	preview contract.ObjectManagementPreview
}

func (s *Session) RecoverObjectManagement(evidence contract.ObjectManagementRecoveryEvidence) (contract.ObjectManagementVerificationLease, error) {
	e, ok := evidence.(*objectManagementRecovery)
	if !ok || e == nil || e.object.ProfileID != s.profileID || e.binding != s.managementBinding || e.preview.Object != e.object {
		return nil, contract.ErrRevoked
	}
	l, err := s.ReserveObjectManagement(e.object)
	if err != nil {
		return nil, err
	}
	return &objectManagementVerifier{lease: l.(*objectManagementLease), preview: e.preview.Clone()}, nil
}
func (v *objectManagementVerifier) Object() contract.ObjectRef { return v.lease.Object() }
func (v *objectManagementVerifier) Generation() uint64         { return v.lease.Generation() }
func (v *objectManagementVerifier) Close() error               { return v.lease.Close() }
func (v *objectManagementVerifier) Verify(ctx context.Context) (contract.ObjectManagementVerification, error) {
	out := contract.ObjectManagementVerification{Generation: v.Generation(), Snapshot: contract.ObjectManagementSnapshot{Object: v.Object()}}
	ctx, done, e := v.lease.begin(ctx)
	if e != nil {
		return out, e
	}
	defer done()
	c, e := v.lease.client()
	if e != nil {
		return out, e
	}
	defer c.Close()
	out.Snapshot, e = v.lease.observe(ctx, c, v.preview.Draft.Destination)
	if e == nil && ctx.Err() != nil {
		e = ctx.Err()
	}
	if e == nil {
		out.Matched = managementMatched(v.preview, out.Snapshot)
	}
	return out, e
}

var _ contract.ObjectManagementRecoveryProvider = (*Session)(nil)
var _ contract.ObjectManagementVerificationLease = (*objectManagementVerifier)(nil)
