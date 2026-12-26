package dynamodb

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type dataBoundary struct {
	public contract.DataCursor
	native *ItemCursor
}
type dataLease struct {
	s               *Session
	object          contract.ObjectRef
	mu, pageMu      sync.Mutex
	ctx             context.Context
	cancel          context.CancelFunc
	closed, retired bool
	done            chan struct{}
	work            sync.WaitGroup
	slots           chan struct{}
	key             [32]byte
	table           *Table
	// Only the page executor owns these fields; Close waits for its acknowledgement.
	client       *Client
	reader       *ItemReader
	selection    string
	limit        int
	sequence     uint64
	boundaries   map[string]dataBoundary
	plan         *dataWritePlan
	planning     bool
	writeBlocked bool
}

func dataCapabilities() contract.Capabilities {
	return contract.Capabilities{Documents: true, Metadata: true, Count: true, FieldChunks: true, EditableTables: true}
}
func (s *Session) DataDocumentCapabilities() contract.Capabilities { return dataCapabilities() }
func (s *Session) ReserveDataDocument(o contract.ObjectRef) (contract.DataDocumentLease, error) {
	if e := s.checkNamespace(o.Namespace()); e != nil {
		return nil, e
	}
	if o.Kind != "table" || !validTableName(o.Name) {
		return nil, ErrInvalid
	}
	l := &dataLease{s: s, object: o, done: make(chan struct{}), slots: make(chan struct{}, 4)}
	if _, e := rand.Read(l.key[:]); e != nil {
		return nil, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, contract.ErrRevoked
	}
	if len(s.documents) >= 32 {
		return nil, ErrBounds
	}
	l.ctx, l.cancel = context.WithCancel(s.ctx)
	if s.documents == nil {
		s.documents = map[*dataLease]bool{}
	}
	s.documents[l] = true
	return l, nil
}
func (l *dataLease) Runtime() contract.DataRuntime {
	return contract.DataRuntime{
		Capabilities: dataCapabilities(), PageFailureRequiresReopen: true, NativeFieldMetadata: true,
		AdvancedLoader: l.page, RowReader: l.row, Chunk: l.chunk, CountObservation: l.count, TableMetadata: l.metadata, TableInfo: l.info,
		CountRequest: dataCountRequest, FilteredCount: l.filteredCount,
		NativeReceipts: true, SequentialWrites: true,
		EditKinds: []string{"insert", "update", "delete", "replace"}, PreviewEditKinds: []string{"insert", "update", "delete", "replace"},
		// DynamoDB writes use one complete JSON document editor so native number,
		// binary, set, null and nested values keep their exact typed encoding.
		EditValueKinds:       []contract.CellKind{contract.JSON},
		MutationPresentation: dynamodbWritePresentation(), ReceiptPresentation: dynamodbReceiptPresentation(),
		PreviewEdits: l.previewEdits, SubmitEdits: l.submitEdits,
		FilterColumns: []string{}, SortColumns: []string{}, ExportFormats: []string{},
		Selector:           contract.DataSelector{Dialect: "dynamodb", Column: "_dynamodb_request", Mode: "dynamodb_native", Validate: validateDataSelection},
		ReadDescription:    func(contract.DataOptions) string { return "DynamoDB Query / Scan" },
		ReadScopeHint:      "实时原生游标读取；分页和全表计数是独立观测结果。",
		FieldReadScopeHint: "完整条目读取会核验原始已观测属性；条目变化后须重新读取页面。",
	}
}
func (l *dataLease) identity(id int64, db, name string) error {
	if id != l.object.ProfileID || db != l.object.Catalog || name != l.object.Name {
		return ErrInvalid
	}
	return l.s.checkNamespace(l.object.Namespace())
}
func (l *dataLease) begin(ctx context.Context) (context.Context, func(), error) {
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
	select {
	case l.slots <- struct{}{}:
	default:
		l.mu.Unlock()
		return nil, nil, ErrBusy
	}
	l.work.Add(1)
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(l.ctx, cancel)
	l.mu.Unlock()
	child, done, e := l.s.request(child)
	finish := func() { stop(); cancel(); <-l.slots; l.work.Done() }
	if e != nil {
		finish()
		return nil, nil, e
	}
	return child, func() { done(); finish() }, nil
}
func (l *dataLease) sign(v any) string {
	raw, _ := json.Marshal(v)
	l.mu.Lock()
	key := l.key
	l.mu.Unlock()
	h := hmac.New(sha256.New, key[:])
	h.Write(raw)
	return hex.EncodeToString(h.Sum(nil))
}
func (l *dataLease) original(ctx context.Context, c *Client, receipts *[]Receipt) (Table, error) {
	t, r, e := c.Table(ctx, l.object.Name)
	if receipts != nil {
		*receipts = append(*receipts, r.Clone())
	}
	if e != nil {
		return t, e
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.table == nil {
		copy := t.Clone()
		l.table = &copy
	} else if !bytes.Equal(tableReadIdentity(*l.table), tableReadIdentity(t)) {
		return t, ErrMetadataChanged
	}
	return t, nil
}
func (l *dataLease) readEvidence(receipts []Receipt) string {
	raw, _ := json.Marshal(struct {
		Object   contract.ObjectRef
		Requests []Receipt
	}{l.object, receipts})
	return string(raw)
}
func (l *dataLease) readFailure(receipts []Receipt, e error) error {
	if e == nil {
		return nil
	}
	for _, r := range receipts {
		if r.Submitted {
			return &contract.DataReadError{Object: l.object, NativeJSON: l.readEvidence(receipts), Err: e}
		}
	}
	return e
}
func (l *dataLease) Close() error {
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
	if l.client != nil {
		l.client.Close()
		l.client = nil
	}
	l.reader = nil
	l.boundaries = nil
	l.mu.Lock()
	clear(l.key[:])
	l.table = nil
	if l.plan != nil && !l.plan.consumed {
		l.plan.releaseLocked()
		l.plan = nil
	}
	l.mu.Unlock()
	l.s.mu.Lock()
	delete(l.s.documents, l)
	l.s.mu.Unlock()
	close(l.done)
	return nil
}

var _ contract.DataDocumentsProvider = (*Session)(nil)
var _ contract.DataDocumentFeaturesProvider = (*Session)(nil)
