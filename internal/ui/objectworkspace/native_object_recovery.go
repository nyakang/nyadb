package objectworkspace

import (
	"context"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func (s *State) nativeObjectDocumentActive(d *Document) bool {
	return d.NativeObjectManagementMode() && (s.deps.DocumentActive == nil || s.deps.DocumentActive(d.id)) && s.session().ProfileID == d.profileID
}
func (s *State) CanRecoverNativeObjectManagement(d *Document) bool {
	if !s.nativeObjectDocumentActive(d) || d.loading || d.nativeObjects.abandoned || s.deps.NativeObjectManagementFor == nil {
		return false
	}
	x, w := d.nativeObjects, s.sessionFor(d.profileID)
	return x.last.Recovery != nil && w.Connected && w.ProfileID == d.profileID && (x.lost || w.Generation != x.generation) && (x.verifier == nil || x.verificationGeneration != w.Generation)
}
func (s *State) RecoverNativeObjectManagement(d *Document) {
	if !s.CanRecoverNativeObjectManagement(d) {
		return
	}
	x := d.nativeObjects
	p, e := s.deps.NativeObjectManagementFor(d.profileID)
	if e != nil {
		d.err = e.Error()
		return
	}
	recovery, ok := p.(contract.ObjectManagementRecoveryProvider)
	if !ok {
		d.err = contract.ErrUnsupported.Error()
		return
	}
	v, e := recovery.RecoverObjectManagement(x.last.Recovery)
	if e != nil {
		d.err = e.Error()
		return
	}
	if v == nil {
		d.err = contract.ErrUnsupported.Error()
		return
	}
	if v.Object() != d.object || v.Generation() != s.sessionFor(d.profileID).Generation {
		v.Close()
		d.err = contract.ErrRevoked.Error()
		return
	}
	if x.verifier != nil {
		x.verifier.Close()
	}
	if x.lease != nil {
		x.lease.Close()
		x.lease = nil
	}
	x.verifier, x.verificationGeneration = v, v.Generation()
	x.lost = true
	x.plan, x.observation = nil, nil
	x.showingPreview, x.guarding = false, false
	x.revision++
	d.err = ""
	x.status = "只读核验已恢复，请显式核验；原请求不会重放"
	x.verificationFresh = false
}
func (s *State) CanVerifyNativeObjectManagement(d *Document) bool {
	if !s.nativeObjectDocumentActive(d) || d.loading || d.nativeObjects.abandoned {
		return false
	}
	x, w := d.nativeObjects, s.sessionFor(d.profileID)
	if !x.attempted || x.last.Preview.Request.Path == "" || !w.Connected || w.ProfileID != d.profileID {
		return false
	}
	if x.verifier != nil {
		return x.verificationGeneration == w.Generation
	}
	return s.nativeObjectsReady(d) && x.lease != nil
}
func (s *State) runRecoveredNativeObjects(d *Document, invalidate func(), v contract.ObjectManagementVerificationLease) {
	x := d.nativeObjects
	d.request++
	request, generation := d.request, v.Generation()
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel, d.loading, d.err = cancel, true, ""
	x.status, x.verificationFresh = "", false
	x.cancelRequested, x.leaveAcknowledged = false, false
	out := make(chan nativeObjectReply, 1)
	x.results = out
	go func() {
		result, e := v.Verify(ctx)
		out <- nativeObjectReply{request: request, generation: generation, operation: "recovery_verify", verification: result.Clone(), err: e}
		if invalidate != nil {
			invalidate()
		}
	}()
}
