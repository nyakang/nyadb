package dbruntime

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func (m *Manager) ObjectManagement(id int64) (contract.ObjectManagementProvider, error) {
	published, e := m.Session(id)
	if e != nil {
		return nil, e
	}
	s := published.(*session)
	if _, e = contract.Require[contract.ObjectManagementProvider](s.raw); e != nil {
		return nil, e
	}
	return s, nil
}
func (s *session) SupportsObjectManagement(o contract.ObjectRef, action string) bool {
	if s.require(s.Capabilities().Metadata, o.ProfileID) != nil {
		return false
	}
	p, e := contract.Require[contract.ObjectManagementProvider](s.raw)
	return e == nil && p.SupportsObjectManagement(o, action)
}
func (s *session) ReserveObjectManagement(o contract.ObjectRef) (contract.ObjectManagementLease, error) {
	if e := s.require(s.Capabilities().Metadata, o.ProfileID); e != nil {
		return nil, e
	}
	p, e := contract.Require[contract.ObjectManagementProvider](s.raw)
	if e != nil {
		return nil, e
	}
	raw, e := p.ReserveObjectManagement(o)
	if e != nil {
		return nil, e
	}
	if raw == nil {
		return nil, contract.ErrUnsupported
	}
	if raw.Object() != o || raw.Generation() == 0 {
		return nil, errors.Join(contract.ErrRevoked, raw.Close())
	}
	if e = s.require(s.Capabilities().Metadata, o.ProfileID); e != nil {
		return nil, errors.Join(e, raw.Close())
	}
	return &objectManagementLease{session: s, raw: raw, object: o, rawGeneration: raw.Generation()}, nil
}

type objectManagementLease struct {
	session       *session
	raw           contract.ObjectManagementLease
	object        contract.ObjectRef
	rawGeneration uint64
	closed        atomic.Bool
	closeOnce     sync.Once
	closeErr      error
	mu            sync.Mutex
	last          contract.ObjectManagementResult
}
type objectManagementObservation struct {
	owner    *objectManagementLease
	raw      contract.ObjectManagementObservation
	snapshot contract.ObjectManagementSnapshot
	valid    bool
}
type objectManagementPlan struct {
	owner   *objectManagementLease
	raw     contract.ObjectManagementPlan
	preview contract.ObjectManagementPreview
}

func (d *objectManagementLease) Object() contract.ObjectRef { return d.object }
func (d *objectManagementLease) Generation() uint64         { return d.session.generation }
func (o *objectManagementObservation) Snapshot() contract.ObjectManagementSnapshot {
	return o.snapshot.Clone()
}
func (p *objectManagementPlan) Preview() contract.ObjectManagementPreview { return p.preview.Clone() }
func (d *objectManagementLease) check() error {
	if d.closed.Load() {
		return contract.ErrRevoked
	}
	return d.session.require(d.session.Capabilities().Metadata, d.object.ProfileID)
}
func (d *objectManagementLease) Read(ctx context.Context, destination string) (contract.ObjectManagementObservation, error) {
	if e := d.check(); e != nil {
		return nil, e
	}
	raw, e := d.raw.Read(ctx, destination)
	post := d.check()
	if raw == nil {
		return nil, errors.Join(e, post, contract.ErrObjectManagementChanged)
	}
	snapshot := raw.Snapshot().Clone()
	if snapshot.Object != d.object || snapshot.Destination != destination {
		return nil, errors.Join(e, post, contract.ErrRevoked)
	}
	return &objectManagementObservation{owner: d, raw: raw, snapshot: snapshot, valid: e == nil && post == nil}, errors.Join(e, post)
}
func (d *objectManagementLease) Prepare(observation contract.ObjectManagementObservation, draft contract.ObjectManagementDraft) (contract.ObjectManagementPlan, error) {
	if e := d.check(); e != nil {
		return nil, e
	}
	o, ok := observation.(*objectManagementObservation)
	if !ok || o == nil || o.owner != d || !o.valid {
		return nil, contract.ErrObjectManagementChanged
	}
	raw, e := d.raw.Prepare(o.raw, draft)
	if e != nil {
		return nil, e
	}
	if raw == nil {
		return nil, contract.ErrUnsupported
	}
	preview := raw.Preview().Clone()
	if preview.Object != d.object || preview.Before.Object != d.object || preview.Generation != d.rawGeneration || preview.Draft != draft {
		return nil, contract.ErrRevoked
	}
	if e = d.check(); e != nil {
		return nil, e
	}
	preview.Generation = d.Generation()
	return &objectManagementPlan{owner: d, raw: raw, preview: preview}, nil
}
func (d *objectManagementLease) retained() contract.ObjectManagementResult {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.last.Clone()
}
func (d *objectManagementLease) publish(r contract.ObjectManagementResult) (contract.ObjectManagementResult, error) {
	if r.Preview.Request.Path == "" {
		return d.retained(), nil
	}
	if r.Preview.Object != d.object || r.Preview.Before.Object != d.object || r.Preview.Generation != d.rawGeneration {
		return d.retained(), contract.ErrRevoked
	}
	for _, snapshot := range []contract.ObjectManagementSnapshot{r.Preflight, r.Verification} {
		if snapshot.Object.ProfileID != 0 && snapshot.Object != d.object {
			return d.retained(), contract.ErrRevoked
		}
	}
	r = r.Clone()
	r.Preview.Generation = d.Generation()
	if r.Recovery != nil {
		if r.Recovery.Object() != d.object {
			return d.retained(), contract.ErrRevoked
		}
		r.Recovery = &objectManagementRecovery{manager: d.session.manager, object: d.object, kind: d.session.kind, generation: d.Generation(), raw: r.Recovery}
	}
	d.mu.Lock()
	if !d.closed.Load() {
		d.last = r.Clone()
	}
	d.mu.Unlock()
	return r, nil
}
func (d *objectManagementLease) Submit(ctx context.Context, plan contract.ObjectManagementPlan, confirmation contract.ObjectManagementConfirmation) (contract.ObjectManagementResult, error) {
	if e := d.check(); e != nil {
		return d.retained(), e
	}
	p, ok := plan.(*objectManagementPlan)
	if !ok || p == nil || p.owner != d {
		return d.retained(), contract.ErrObjectManagementChanged
	}
	r, e := d.raw.Submit(ctx, p.raw, confirmation)
	// Translate only the captured original generation, including a late receipt.
	// Revocation never substitutes the replacement session or retries the write.
	result, publication := d.publish(r)
	return result, errors.Join(e, publication, d.check())
}
func (d *objectManagementLease) Verify(ctx context.Context) (contract.ObjectManagementResult, error) {
	if e := d.check(); e != nil {
		return d.retained(), e
	}
	r, e := d.raw.Verify(ctx)
	if post := d.check(); post != nil {
		return d.retained(), errors.Join(e, post)
	}
	result, publication := d.publish(r)
	return result, errors.Join(e, publication)
}
func (d *objectManagementLease) Close() error {
	d.closeOnce.Do(func() {
		d.closed.Store(true)
		d.closeErr = d.raw.Close()
		d.mu.Lock()
		d.last = contract.ObjectManagementResult{}
		d.mu.Unlock()
	})
	return d.closeErr
}

var _ contract.ObjectManagementProvider = (*session)(nil)
var _ contract.ObjectManagementLease = (*objectManagementLease)(nil)
