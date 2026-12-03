package milvus

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type objectManagementObservation struct {
	owner    *objectManagementLease
	snapshot contract.ObjectManagementSnapshot
}

func (o *objectManagementObservation) Snapshot() contract.ObjectManagementSnapshot {
	return o.snapshot.Clone()
}

type objectManagementPlan struct {
	owner       *objectManagementLease
	observation *objectManagementObservation
	preview     contract.ObjectManagementPreview
	consumed    bool // Protected by owner.mu.
}

func (p *objectManagementPlan) Preview() contract.ObjectManagementPreview { return p.preview.Clone() }

type objectManagementLease struct {
	s            *Session
	object       contract.ObjectRef
	mu           sync.Mutex
	ctx          context.Context
	cancel       context.CancelFunc
	done         chan struct{}
	work         sync.WaitGroup
	closed, busy bool
	sequence     uint64
	observation  *objectManagementObservation
	plan         *objectManagementPlan
	last         *contract.ObjectManagementResult
}

func (s *Session) SupportsObjectManagement(o contract.ObjectRef, action string) bool {
	if s.checkNamespace(o.Namespace()) != nil {
		return false
	}
	switch o.Kind {
	case "collection", "table":
		return validName(o.Name) && (action == "rename_collection" || action == "drop_collection")
	case "database":
		return o.Name == o.Catalog && o.Catalog != "default" && action == "drop_database"
	}
	return false
}
func (s *Session) ReserveObjectManagement(o contract.ObjectRef) (contract.ObjectManagementLease, error) {
	if !s.SupportsObjectManagement(o, "drop_collection") && !s.SupportsObjectManagement(o, "drop_database") {
		return nil, contract.ErrUnsupported
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, contract.ErrRevoked
	}
	if len(s.management) >= 32 {
		return nil, ErrBounds
	}
	ctx, cancel := context.WithCancel(s.ctx)
	l := &objectManagementLease{s: s, object: o, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	if s.management == nil {
		s.management = make(map[*objectManagementLease]bool)
	}
	s.management[l] = true
	return l, nil
}
func (l *objectManagementLease) Object() contract.ObjectRef { return l.object }
func (l *objectManagementLease) Generation() uint64         { return l.s.Generation() }
func (l *objectManagementLease) begin(ctx context.Context) (context.Context, func(), error) {
	if ctx == nil {
		return nil, nil, ErrInvalid
	}
	if e := ctx.Err(); e != nil {
		return nil, nil, e
	}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil, nil, contract.ErrRevoked
	}
	if l.busy {
		l.mu.Unlock()
		return nil, nil, ErrBusy
	}
	l.busy = true
	l.work.Add(1)
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(l.ctx, cancel)
	l.mu.Unlock()
	finish := func() {
		stop()
		cancel()
		l.mu.Lock()
		l.busy = false
		l.mu.Unlock()
		l.work.Done()
	}
	child, done, e := l.s.request(child)
	if e != nil {
		finish()
		return nil, nil, e
	}
	return child, func() { done(); finish() }, nil
}

// Management reads must also work after dropping the connection's configured
// database. Capture the original transport/authentication without a handshake
// against that now-absent namespace; the operation itself validates its target.
func (l *objectManagementLease) client() (*Client, error) {
	l.s.mu.Lock()
	defer l.s.mu.Unlock()
	if l.s.closed {
		return nil, contract.ErrRevoked
	}
	return newCapturedClient(l.s.config, l.s.secret, l.s.tlsConfig, l.s.security), nil
}
func (l *objectManagementLease) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		<-l.done
		return nil
	}
	l.closed = true
	l.cancel()
	l.mu.Unlock()
	l.work.Wait()
	l.mu.Lock()
	l.observation = nil
	l.plan = nil
	l.last = nil
	l.mu.Unlock()
	l.s.mu.Lock()
	delete(l.s.management, l)
	l.s.mu.Unlock()
	close(l.done)
	return nil
}
func managementReceipt(r Receipt) contract.ObjectManagementReceipt {
	return contract.ObjectManagementReceipt{Request: contract.ObjectManagementRequest{Method: r.Request.Method, Path: r.Request.Path, Body: r.Request.Clone().Body}, Submitted: r.Submitted, ResponseComplete: r.ResponseComplete, OutcomeUnknown: r.WriteOutcomeUnknown, Status: r.Status, ContentType: r.ContentType, Body: r.Clone().Body}
}
func (l *objectManagementLease) Read(ctx context.Context, destination string) (contract.ObjectManagementObservation, error) {
	if destination != "" && (!validName(destination) || (l.object.Kind != "collection" && l.object.Kind != "table") || destination == l.object.Name) {
		return nil, ErrInvalid
	}
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	l.mu.Lock()
	if l.last != nil {
		l.mu.Unlock()
		return nil, contract.ErrObjectManagementSettled
	}
	l.observation = nil
	l.plan = nil
	l.sequence++
	sequence := l.sequence
	l.mu.Unlock()
	c, e := l.client()
	if e != nil {
		return nil, e
	}
	defer c.Close()
	snapshot, e := l.observe(ctx, c, destination)
	snapshot.Sequence = sequence
	o := &objectManagementObservation{owner: l, snapshot: snapshot.Clone()}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || ctx.Err() != nil {
		return o, contract.ErrRevoked
	}
	if e != nil {
		return o, e
	}
	l.observation = o
	return o, nil
}
func (l *objectManagementLease) Prepare(observation contract.ObjectManagementObservation, draft contract.ObjectManagementDraft) (contract.ObjectManagementPlan, error) {
	if !l.s.SupportsObjectManagement(l.object, draft.Action) {
		return nil, contract.ErrUnsupported
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil, contract.ErrRevoked
	}
	if l.busy {
		return nil, ErrBusy
	}
	if l.last != nil {
		return nil, contract.ErrObjectManagementSettled
	}
	o, ok := observation.(*objectManagementObservation)
	if !ok || o == nil || o.owner != l || o != l.observation {
		return nil, contract.ErrObjectManagementChanged
	}
	if !o.snapshot.DatabaseExists || !o.snapshot.ObjectExists {
		return nil, contract.ErrObjectManagementChanged
	}
	if draft.Destination != o.snapshot.Destination {
		return nil, contract.ErrObjectManagementChanged
	}
	if draft.Action == "rename_collection" {
		if !validName(draft.Destination) || draft.Destination == l.object.Name {
			return nil, ErrInvalid
		}
		if o.snapshot.DestinationExists {
			return nil, contract.ErrNamespaceExists
		}
	} else if draft.Destination != "" {
		return nil, ErrInvalid
	}
	if draft.Action == "drop_database" && len(o.snapshot.Collections) > 0 {
		return nil, contract.ErrNamespaceNotEmpty
	}
	op := "collections/drop"
	body := map[string]any{"dbName": l.object.Catalog, "collectionName": l.object.Name}
	if draft.Action == "rename_collection" {
		op = "collections/rename"
		body["newCollectionName"] = draft.Destination
	}
	if draft.Action == "drop_database" {
		op = "databases/drop"
		delete(body, "collectionName")
	}
	raw, _ := json.Marshal(body)
	r := Request{Method: "POST", Path: "/v2/vectordb/" + op, Body: raw}
	p := &objectManagementPlan{owner: l, observation: o, preview: contract.ObjectManagementPreview{Object: l.object, Generation: l.Generation(), Draft: draft, Before: o.snapshot.Clone(), Request: contract.ObjectManagementRequest{Method: r.Method, Path: r.Path, Body: r.Body}, NonAtomicName: true}}
	l.plan = p
	return p, nil
}

var _ contract.ObjectManagementProvider = (*Session)(nil)
var _ contract.ObjectManagementLease = (*objectManagementLease)(nil)
