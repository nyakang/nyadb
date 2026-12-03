package objectworkspace

import (
	"context"
	"encoding/json"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
)

type nativeObjectDocument struct {
	status                                                                                                                string
	verificationFresh                                                                                                     bool
	lease                                                                                                                 contract.ObjectManagementLease
	verifier                                                                                                              contract.ObjectManagementVerificationLease
	verificationGeneration                                                                                                uint64
	lastVerificationGeneration                                                                                            uint64
	export                                                                                                                *nativeObjectExport
	exportPath, exportError                                                                                               string
	generation, revision                                                                                                  uint64
	form, baseline, readForm, preparedForm                                                                                contract.ObjectManagementDraft
	observation                                                                                                           contract.ObjectManagementObservation
	snapshot                                                                                                              contract.ObjectManagementSnapshot
	plan                                                                                                                  contract.ObjectManagementPlan
	preview                                                                                                               contract.ObjectManagementPreview
	last                                                                                                                  contract.ObjectManagementResult
	results                                                                                                               <-chan nativeObjectReply
	confirmation                                                                                                          string
	tab                                                                                                                   int
	showingPreview, reviewed, acceptName, attempted, lost, abandoned, guard, guarding, leaveAcknowledged, cancelRequested bool
	next                                                                                                                  func(ui.Services)
}
type nativeObjectReply struct {
	request, generation uint64
	operation           string
	form                contract.ObjectManagementDraft
	observation         contract.ObjectManagementObservation
	snapshot            contract.ObjectManagementSnapshot
	result              contract.ObjectManagementResult
	verification        contract.ObjectManagementVerification
	err                 error
}
type NativeObjectManagementEvent struct {
	Object     contract.ObjectRef
	Generation uint64
	Result     contract.ObjectManagementResult
}

func (s *State) NativeObjectManagementSupported(o contract.ObjectRef, action string) bool {
	if s.deps.NativeObjectManagementFor == nil {
		return false
	}
	p, e := s.deps.NativeObjectManagementFor(o.ProfileID)
	return e == nil && p != nil && p.SupportsObjectManagement(o, action)
}
func (s *State) OpenNativeObjectManagement(id uint64, o contract.ObjectRef, action string) *Document {
	if id == 0 || !s.NativeObjectManagementSupported(o, action) {
		return nil
	}
	if previous := s.documents[id]; previous != nil {
		s.Close(previous)
	}
	form := contract.ObjectManagementDraft{Action: action}
	d := &Document{id: id, profileID: o.ProfileID, object: o, database: o.Catalog, table: o.Name, objectKind: "原生对象管理", nativeObjects: &nativeObjectDocument{form: form, baseline: form}}
	s.documents[id] = d
	return d
}
func (d *Document) NativeObjectManagementMode() bool {
	return d != nil && !d.closed && d.nativeObjects != nil
}
func (x *nativeObjectDocument) dirty() bool {
	return x != nil && !x.abandoned && (x.form != x.baseline || x.attempted && !x.leaveAcknowledged)
}
func (s *State) nativeObjectsReady(d *Document) bool {
	if !d.NativeObjectManagementMode() || d.loading || d.nativeObjects.lost || d.nativeObjects.abandoned || s.session().ProfileID != d.profileID {
		return false
	}
	if s.deps.DocumentActive != nil && !s.deps.DocumentActive(d.id) {
		return false
	}
	w := s.sessionFor(d.profileID)
	x := d.nativeObjects
	return w.Connected && w.ProfileID == d.profileID && (x.lease == nil || w.Generation == x.generation)
}
func (s *State) NativeObjectManagementForm(d *Document) contract.ObjectManagementDraft {
	if !d.NativeObjectManagementMode() {
		return contract.ObjectManagementDraft{}
	}
	return d.nativeObjects.form
}
func (s *State) SetNativeObjectManagementForm(d *Document, f contract.ObjectManagementDraft) bool {
	if !s.nativeObjectsReady(d) {
		return false
	}
	x := d.nativeObjects
	if x.attempted || x.showingPreview || x.guarding || !s.NativeObjectManagementSupported(d.object, f.Action) {
		return false
	}
	if x.form != f {
		x.form = f
		x.plan = nil
		x.observation = nil
		x.revision++
		x.leaveAcknowledged = false
	}
	return true
}
func (s *State) ReadNativeObjectManagement(d *Document, invalidate func()) {
	if !s.nativeObjectsReady(d) {
		return
	}
	x := d.nativeObjects
	if x.attempted || x.showingPreview || x.guarding {
		return
	}
	if x.lease == nil {
		p, e := s.deps.NativeObjectManagementFor(d.profileID)
		if e != nil {
			d.err = e.Error()
			return
		}
		if p == nil {
			d.err = contract.ErrUnsupported.Error()
			return
		}
		l, e := p.ReserveObjectManagement(d.object)
		if e != nil {
			d.err = e.Error()
			return
		}
		if l.Object() != d.object || l.Generation() != s.sessionFor(d.profileID).Generation {
			l.Close()
			d.err = contract.ErrRevoked.Error()
			return
		}
		x.lease, x.generation = l, l.Generation()
	}
	f := x.form
	x.observation = nil
	x.plan = nil
	x.revision++
	s.runNativeObjects(d, invalidate, "read", func(ctx context.Context, l contract.ObjectManagementLease) nativeObjectReply {
		o, e := l.Read(ctx, f.Destination)
		var snapshot contract.ObjectManagementSnapshot
		if o != nil {
			snapshot = o.Snapshot()
		}
		return nativeObjectReply{form: f, observation: o, snapshot: snapshot, err: e}
	})
}
func (s *State) PrepareNativeObjectManagement(d *Document) error {
	if !s.nativeObjectsReady(d) {
		return contract.ErrRevoked
	}
	x := d.nativeObjects
	if x.attempted || x.guarding || x.observation == nil || x.readForm != x.form {
		return contract.ErrObjectManagementChanged
	}
	p, e := x.lease.Prepare(x.observation, x.form)
	if e != nil {
		d.err = e.Error()
		return e
	}
	x.plan = p
	x.preview = p.Preview()
	x.preparedForm = x.form
	x.showingPreview = true
	x.confirmation = ""
	x.acceptName = false
	x.reviewed = false
	x.leaveAcknowledged = false
	x.revision++
	d.err = ""
	return nil
}
func (s *State) SetNativeObjectConfirmation(d *Document, name string, accept, reviewed bool) {
	if !s.nativeObjectsReady(d) {
		return
	}
	x := d.nativeObjects
	if x.attempted || x.guarding {
		return
	}
	x.confirmation, x.acceptName, x.reviewed = name, accept, reviewed
}
func (s *State) CanSubmitNativeObjectManagement(d *Document) bool {
	if !s.nativeObjectsReady(d) {
		return false
	}
	x := d.nativeObjects
	_, truncated := taskPreview(nativeObjectPreviewText(x.preview))
	return !x.attempted && !x.guarding && x.showingPreview && x.plan != nil && x.form == x.preparedForm && x.confirmation == d.object.Name && x.acceptName && (!truncated || x.reviewed)
}
func (s *State) SubmitNativeObjectManagement(d *Document, services ui.Services) {
	if !s.CanSubmitNativeObjectManagement(d) {
		return
	}
	x := d.nativeObjects
	p, revision, form, generation := x.plan, x.revision, x.form, x.generation
	confirmation := contract.ObjectManagementConfirmation{Name: x.confirmation, AcceptNonAtomicName: x.acceptName}
	x.guarding = true
	next := func(sv ui.Services) {
		if !d.NativeObjectManagementMode() || !x.guarding || x.revision != revision {
			return
		}
		x.guarding = false
		if !s.nativeObjectsReady(d) || x.form != form || s.sessionFor(d.profileID).Generation != generation {
			d.err = contract.ErrRevoked.Error()
			return
		}
		x.attempted = true
		x.showingPreview = false
		x.plan = nil
		x.observation = nil
		s.runNativeObjects(d, sv.Invalidate, "submit", func(ctx context.Context, l contract.ObjectManagementLease) nativeObjectReply {
			r, e := l.Submit(ctx, p, confirmation)
			return nativeObjectReply{result: r.Clone(), err: e}
		})
	}
	if s.deps.BeforeNativeObjects != nil && s.deps.BeforeNativeObjects(services, d.id, generation, p.Preview(), next) {
		return
	}
	next(services)
}
func (s *State) NativeObjectManagementGuardPending(d *Document) bool {
	return d.NativeObjectManagementMode() && d.nativeObjects.guarding
}

// A suspended host continuation is valid for exactly this confirmation revision.
func (s *State) NativeObjectManagementGuardSequence(d *Document) uint64 {
	if !s.NativeObjectManagementGuardPending(d) {
		return 0
	}
	return d.nativeObjects.revision
}
func (s *State) CancelNativeObjectManagementGuard(d *Document) {
	if !d.NativeObjectManagementMode() {
		return
	}
	x := d.nativeObjects
	x.guarding = false
	x.revision++
}
func (s *State) VerifyNativeObjectManagement(d *Document, invalidate func()) {
	if !s.CanVerifyNativeObjectManagement(d) {
		return
	}
	x := d.nativeObjects
	if x.verifier != nil {
		v := x.verifier
		s.runRecoveredNativeObjects(d, invalidate, v)
		return
	}
	if !x.attempted || x.last.Preview.Request.Path == "" || x.lease == nil {
		return
	}
	s.runNativeObjects(d, invalidate, "verify", func(ctx context.Context, l contract.ObjectManagementLease) nativeObjectReply {
		r, e := l.Verify(ctx)
		return nativeObjectReply{result: r.Clone(), err: e}
	})
}
func (s *State) runNativeObjects(d *Document, invalidate func(), operation string, run func(context.Context, contract.ObjectManagementLease) nativeObjectReply) {
	x := d.nativeObjects
	l, generation := x.lease, x.generation
	d.request++
	request := d.request
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel, d.loading, d.err = cancel, true, ""
	x.status, x.verificationFresh = "", false
	x.cancelRequested, x.leaveAcknowledged = false, false
	out := make(chan nativeObjectReply, 1)
	x.results = out
	go func() {
		r := run(ctx, l)
		r.request, r.generation, r.operation = request, generation, operation
		out <- r
		if invalidate != nil {
			invalidate()
		}
	}()
}
func (s *State) CancelNativeObjectManagement(d *Document) {
	if !d.NativeObjectManagementMode() || !d.loading || d.nativeObjects.cancelRequested {
		return
	}
	d.nativeObjects.cancelRequested = true
	if d.cancel != nil {
		d.cancel()
	}
}
func (s *State) consumeNativeObjects(services ui.Services) {
	for _, d := range s.documents {
		if !d.NativeObjectManagementMode() {
			continue
		}
		x := d.nativeObjects
		if s.deps.DocumentActive != nil && !s.deps.DocumentActive(d.id) {
			continue
		}
		active := s.session().ProfileID
		if active != d.profileID && !(active == 0 && s.deps.DocumentActive != nil && s.deps.DocumentActive(d.id)) {
			continue
		}
		w := s.sessionFor(d.profileID)
		s.consumeNativeObjectExport(d)
		if x.lease != nil && (!w.Connected || w.Generation != x.generation) {
			x.lost = true
			x.verificationFresh = false
			d.err = "原对象管理会话已失效，草稿与回执保留"
		}
		if x.verifier != nil && (!w.Connected || w.Generation != x.verificationGeneration) {
			x.verificationFresh = false
			d.err = "只读核验连接已失效，请显式恢复"
		}
		if x.results == nil {
			continue
		}
		select {
		case r := <-x.results:
			if r.request != d.request {
				continue
			}
			x.results = nil
			d.loading = false
			x.cancelRequested = false
			if d.cancel != nil {
				d.cancel()
				d.cancel = nil
			}
			if r.operation == "recovery_verify" {
				if !w.Connected || w.Generation != r.generation || r.generation != x.verificationGeneration {
					d.err = "只读核验连接已失效，请显式恢复"
					continue
				}
				d.err = ""
				if r.err != nil {
					d.err = r.err.Error()
				} else if r.verification.Snapshot.Object != d.object || r.verification.Generation != r.generation {
					d.err = contract.ErrRevoked.Error()
				} else {
					// Only the new observation changes; original generation, request,
					// state, complete receipt and recovery authority stay immutable.
					x.last.Verification = r.verification.Snapshot.Clone()
					x.last.HasVerification, x.last.Matched = true, r.verification.Matched
					x.lastVerificationGeneration = r.generation
					x.verificationFresh = true
				}
				x.tab = 2
				continue
			}
			if r.operation == "read" {
				x.snapshot = r.snapshot.Clone()
				if r.err == nil && r.form == x.form {
					x.observation = r.observation
					x.readForm = r.form
				}
				x.tab = 1
			}
			if r.operation == "submit" || r.operation == "verify" {
				if r.result.Preview.Request.Path != "" {
					x.last = r.result.Clone()
					x.lastVerificationGeneration = 0
					if r.result.HasVerification {
						x.lastVerificationGeneration = r.generation
						x.verificationFresh = w.Connected && w.Generation == r.generation
					}
				}
				x.tab = 2
			}
			if !w.Connected || w.Generation != r.generation {
				x.lost = true
				d.err = "原对象管理会话已失效，草稿与回执保留"
				continue
			}
			d.err = ""
			if r.err != nil {
				d.err = r.err.Error()
			}
			if (r.operation == "submit" || r.operation == "verify") && x.last.Receipt.Submitted && s.deps.NativeObjectsChanged != nil {
				s.deps.NativeObjectsChanged(services, NativeObjectManagementEvent{Object: d.object, Generation: r.generation, Result: x.last.Clone()})
			}
		default:
		}
	}
}
func (s *State) NativeObjectManagementResult(d *Document) contract.ObjectManagementResult {
	if !d.NativeObjectManagementMode() {
		return contract.ObjectManagementResult{}
	}
	return d.nativeObjects.last.Clone()
}
func nativeObjectJSON(v any) string { raw, _ := json.MarshalIndent(v, "", "  "); return string(raw) }
func nativeObjectEvidence(x *nativeObjectDocument) string {
	return nativeObjectJSON(struct {
		Observation            contract.ObjectManagementSnapshot
		Preview                contract.ObjectManagementPreview
		Result                 contract.ObjectManagementResult
		VerificationGeneration uint64
	}{x.snapshot.Clone(), x.preview.Clone(), x.last.Clone(), x.lastVerificationGeneration})
}
func (s *State) guardNativeObjectsLeave(d *Document, next func(ui.Services)) bool {
	if !d.NativeObjectManagementMode() {
		return false
	}
	x := d.nativeObjects
	if !d.loading && x.export == nil && !x.guarding && (x.leaveAcknowledged || !x.dirty() && !x.showingPreview) {
		return false
	}
	if s.deps.ActivateDesign != nil {
		s.deps.ActivateDesign(d)
	}
	x.guard, x.next = true, next
	return true
}
func (s *State) abandonNativeObjects(d *Document) {
	if !d.NativeObjectManagementMode() || d.loading || d.nativeObjects.export != nil {
		return
	}
	x := d.nativeObjects
	x.guarding = false
	x.revision++
	if x.lease != nil {
		x.lease.Close()
		x.lease = nil
	}
	if x.verifier != nil {
		x.verifier.Close()
		x.verifier = nil
	}
	x.observation = nil
	x.plan = nil
	x.abandoned = true
	x.showingPreview = false
	x.leaveAcknowledged = true
}
func (s *State) closeNativeObjects(d *Document) {
	if d.nativeObjects == nil {
		return
	}
	x := d.nativeObjects
	d.request++
	if d.cancel != nil {
		d.cancel()
	}
	if x.lease != nil {
		x.lease.Close()
	}
	if x.verifier != nil {
		x.verifier.Close()
	}
	if x.export != nil {
		x.export.cancel()
		<-x.export.done
	}
	*x = nativeObjectDocument{}
	d.nativeObjects = nil
}

func nativeObjectPreviewText(p contract.ObjectManagementPreview) string {
	return nativeObjectJSON(struct {
		Request struct {
			Method, Path string
			Body         json.RawMessage
		}
		Object               contract.ObjectRef
		Generation           uint64
		DatabaseID, ObjectID string
		Draft                contract.ObjectManagementDraft
		NonAtomicName        bool
		Before               contract.ObjectManagementSnapshot
	}{Request: struct {
		Method, Path string
		Body         json.RawMessage
	}{p.Request.Method, p.Request.Path, json.RawMessage(p.Request.Body)}, Object: p.Object, Generation: p.Generation, DatabaseID: p.Before.DatabaseID, ObjectID: p.Before.ObjectID, Draft: p.Draft, NonAtomicName: p.NonAtomicName, Before: p.Before.Clone()})
}
