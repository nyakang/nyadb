package influxdb

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type databaseCreateDocument struct {
	s               *Session
	r               contract.DatabaseCreateDocumentRequest
	mu              sync.Mutex
	closed, blocked bool
	ctx             context.Context
	cancel          context.CancelFunc
	active          sync.WaitGroup
	serial          chan struct{}
	done            chan struct{}
	key             [32]byte
	sequence        uint64
	original        *contract.DatabaseCreateOutcome
}

// Creation follows the reference's connection-scoped InfluxQL route, including
// a server's explicit V2 rejection. It does not change a Flux document's language
// or silently substitute the bucket API.
func (s *Session) CanCreateDatabase(t contract.DatabaseCreateTarget) bool {
	n := t.Namespace
	return t.Generation == s.Generation() && n.ProfileID == s.ProfileID() && n.Schema == "" && validIdentity(n.Catalog) && s.Alive()
}

func (s *Session) ReserveDatabaseCreateDocument(r contract.DatabaseCreateDocumentRequest) (contract.DatabaseCreateDocumentLease, error) {
	if !r.Valid() {
		return nil, ErrInvalid
	}
	if !s.CanCreateDatabase(r.Target) {
		return nil, contract.ErrUnsupported
	}
	d := &databaseCreateDocument{s: s, r: r, serial: make(chan struct{}, 1), done: make(chan struct{})}
	if _, err := rand.Read(d.key[:]); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, contract.ErrRevoked
	}
	if s.databaseCreateDocuments[r.DocumentID] != nil {
		return nil, ErrInvalid
	}
	if len(s.databaseCreateDocuments) >= 32 {
		return nil, contract.ErrSQLSessionLimit
	}
	if s.databaseCreateDocuments == nil {
		s.databaseCreateDocuments = make(map[string]*databaseCreateDocument)
	}
	d.ctx, d.cancel = context.WithCancel(s.ctx)
	s.databaseCreateDocuments[r.DocumentID] = d
	return d, nil
}

func (d *databaseCreateDocument) admission(ctx context.Context) (context.Context, func(), error) {
	if ctx == nil {
		return nil, nil, ErrInvalid
	}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil, nil, contract.ErrRevoked
	}
	d.active.Add(1)
	d.mu.Unlock()
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(d.ctx, cancel)
	finish := func() { stop(); cancel(); d.active.Done() }
	select {
	case <-child.Done():
		finish()
		return nil, nil, child.Err()
	case d.serial <- struct{}{}:
	}
	d.mu.Lock()
	closed := d.closed
	d.mu.Unlock()
	if closed || child.Err() != nil || !d.s.CanCreateDatabase(d.r.Target) {
		<-d.serial
		finish()
		return nil, nil, contract.ErrRevoked
	}
	return child, func() { <-d.serial; finish() }, nil
}

func (d *databaseCreateDocument) seal(v contract.DatabaseCreateSnapshot) string {
	v.Revision = ""
	raw, _ := json.Marshal(v)
	mac := hmac.New(sha256.New, d.key[:])
	_, _ = mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil))
}

func (d *databaseCreateDocument) read(ctx context.Context, c *Client) (contract.DatabaseCreateSnapshot, error) {
	out := contract.DatabaseCreateSnapshot{Target: d.r.Target, Engine: "influxdb", NameOnly: true, CreateSQL: "CREATE DATABASE " + quoteIdentifier(d.r.Target.Namespace.Catalog)}
	// Use the same InfluxQL namespace semantics as the proposed creation. Do
	// not use the configured-database fallback to assert a global absence.
	result, _, err := c.InfluxQL(ctx, "", "SHOW DATABASES")
	if err != nil {
		return out, err
	}
	names, err := stringColumn(result, "name")
	if err != nil {
		return out, err
	}
	if len(names) > 4096 {
		return out, ErrBounds
	}
	for _, name := range names {
		out.Exists = out.Exists || name == d.r.Target.Namespace.Catalog
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	if !d.s.CanCreateDatabase(d.r.Target) {
		return out, contract.ErrRevoked
	}
	out.Revision = d.seal(out)
	return out, nil
}

func (d *databaseCreateDocument) Snapshot(ctx context.Context) (contract.DatabaseCreateSnapshot, error) {
	child, done, err := d.admission(ctx)
	if err != nil {
		return contract.DatabaseCreateSnapshot{}, err
	}
	defer done()
	c, err := d.s.open(child)
	if err != nil {
		return contract.DatabaseCreateSnapshot{}, err
	}
	defer c.Close()
	return d.read(child, c)
}

func (d *databaseCreateDocument) Create(ctx context.Context, before contract.DatabaseCreateSnapshot) (out contract.DatabaseCreateOutcome) {
	out.State = "not_executed"
	child, done, err := d.admission(ctx)
	if err != nil {
		out.Error = err
		return
	}
	defer done()
	d.mu.Lock()
	blocked := d.blocked
	settled := d.original != nil && (d.original.Verified || d.original.State == "not_executed")
	d.mu.Unlock()
	if blocked {
		out.Error = contract.ErrDatabaseCreateUnresolved
		if settled {
			out.Error = contract.ErrDatabaseCreateConsumed
		}
		return
	}
	if before.Target != d.r.Target || before.Engine != "influxdb" || !before.NameOnly || before.Exists || before.NativeID != "" || before.DDL != "" || !hmac.Equal([]byte(before.Revision), []byte(d.seal(before))) {
		out.Error = contract.ErrNamespaceChanged
		return
	}
	original, err := d.s.open(child)
	if err != nil {
		out.Error = err
		return
	}
	defer original.Close()
	current, err := d.read(child, original)
	if err != nil {
		out.Error = err
		return
	}
	if current != before {
		out.Error = contract.ErrNamespaceChanged
		return
	}
	if child.Err() != nil {
		out.Error = child.Err()
		return
	}
	if !d.s.CanCreateDatabase(d.r.Target) {
		out.Error = contract.ErrRevoked
		return
	}
	sql := before.CreateSQL
	q, r, callErr := original.InfluxQL(child, "", sql)
	if !r.Submitted {
		out.Error = callErr
		return
	}
	out.State, out.Error = "uncertain", callErr
	if callErr == nil && r.ResponseComplete && len(q.Statements) == 1 && q.Statements[0].ID != nil && *q.Statements[0].ID == 0 && len(q.Statements[0].Series) == 0 {
		out.State = "committed"
	} else if r.ResponseComplete && (r.Status == 401 || r.Status == 403 || len(q.Statements) == 1 && q.Statements[0].Error == "not implemented: CREATE DATABASE" && len(q.Statements[0].Series) == 0) {
		out.State = "not_executed"
	}
	if out.State == "committed" {
		actual, readErr := d.read(child, original)
		if readErr == nil && !actual.Exists {
			readErr = contract.ErrNamespaceChanged
		}
		if readErr == nil {
			last, lastErr := d.read(child, original)
			readErr = lastErr
			if lastErr == nil && last != actual {
				readErr = contract.ErrNamespaceChanged
			}
		}
		out.Error = errors.Join(out.Error, readErr, child.Err())
		if out.Error == nil {
			out.Actual, out.Verified = &actual, true
		}
	}
	if out.State == "uncertain" || out.State == "committed" && !out.Verified {
		out.Error = errors.Join(out.Error, contract.ErrDatabaseCreateUnresolved)
	}
	raw, _ := json.Marshal(r)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sequence++
	out.Receipt = &contract.DatabaseCreateReceipt{DocumentID: d.r.DocumentID, Sequence: d.sequence, Original: before, SQL: sql, NativeJSON: string(raw), State: out.State, Verified: out.Verified, Actual: out.Actual}
	retained := out.Clone()
	d.original = &retained
	// Every submitted creation keeps its first complete receipt. A later read
	// or server-side DROP cannot turn the same confirmation into a second write.
	d.blocked = true
	return out.Clone()
}

func (d *databaseCreateDocument) OriginalOutcome() *contract.DatabaseCreateOutcome {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.original == nil {
		return nil
	}
	out := d.original.Clone()
	return &out
}

func (d *databaseCreateDocument) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		<-d.done
		return nil
	}
	d.closed = true
	d.cancel()
	d.mu.Unlock()
	d.active.Wait()
	d.mu.Lock()
	clear(d.key[:])
	d.original = nil
	d.mu.Unlock()
	d.s.mu.Lock()
	delete(d.s.databaseCreateDocuments, d.r.DocumentID)
	d.s.mu.Unlock()
	close(d.done)
	return nil
}

var _ contract.DatabaseCreateDocumentsProvider = (*Session)(nil)
