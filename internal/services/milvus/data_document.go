package milvus

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type dataLease struct {
	s                      *Session
	object                 contract.ObjectRef
	mu, pageMu             sync.Mutex
	ctx                    context.Context
	cancel                 context.CancelFunc
	closed, pageLost       bool
	done                   chan struct{}
	work                   sync.WaitGroup
	slots                  chan struct{}
	key                    [32]byte
	schemaHash             string
	planning, writeBlocked bool
	plan                   *dataWritePlan
}

func dataCapabilities() contract.Capabilities {
	return contract.Capabilities{Documents: true, Metadata: true, Count: true, FieldChunks: true, EditableTables: true}
}
func (s *Session) DataDocumentCapabilities() contract.Capabilities { return dataCapabilities() }
func (s *Session) ReserveDataDocument(o contract.ObjectRef) (contract.DataDocumentLease, error) {
	if e := s.checkNamespace(o.Namespace()); e != nil {
		return nil, e
	}
	// Preserve original internal table handles; public metadata uses collection.
	if (o.Kind != "collection" && o.Kind != "table") || !validName(o.Name) {
		return nil, contract.ErrUnsupported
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
		s.documents = make(map[*dataLease]bool)
	}
	s.documents[l] = true
	return l, nil
}
func (l *dataLease) Runtime() contract.DataRuntime {
	return contract.DataRuntime{Capabilities: dataCapabilities(), PageFailureRequiresReopen: true, NativeFieldMetadata: true,
		NativeReceipts: true, SequentialWrites: true, InsertOmittedValues: true,
		EditKinds: []string{"insert", "update", "delete"}, PreviewEditKinds: []string{"insert", "update", "delete"},
		EditValueKinds: []contract.CellKind{contract.Null, contract.Text, contract.Integer, contract.Decimal, contract.Floating, contract.Boolean, contract.JSON},
		PreviewEdits:   l.previewEdits, SubmitEdits: l.submitEdits, MutationPresentation: writePresentation(), ReceiptPresentation: writeReceiptPresentation(),
		AdvancedLoader: l.page, RowReader: l.row, Chunk: l.chunk, CountObservation: l.count, TableMetadata: l.metadata, TableInfo: l.info,
		FilterColumns: []string{}, SortColumns: []string{}, ExportFormats: []string{},
		Selector: contract.DataSelector{Dialect: "milvus", Column: "_milvus_request", Mode: "milvus_native", Validate: validateDataSelection},
		ReadDescription: func(o contract.DataOptions) string {
			selection, e := selectionOptions(o)
			if e == nil && selection.search {
				return "POST /v2/vectordb/entities/search"
			}
			return "POST /v2/vectordb/entities/query"
		},
		ReadScopeHint: "实时分页可能重复或遗漏记录；集合计数独立读取。", FieldReadScopeHint: "字段续读校验原始记录；记录变化时请重新加载页面。"}
}

func (l *dataLease) identity(id int64, db, name string) error {
	if id != l.object.ProfileID || (db != "" && db != l.object.Catalog) || name != l.object.Name {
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
	child, parentDone, e := l.s.request(child)
	finish := func() { stop(); cancel(); <-l.slots; l.work.Done() }
	if e != nil {
		finish()
		return nil, nil, e
	}
	return child, func() { parentDone(); finish() }, nil
}
func (l *dataLease) client(ctx context.Context) (*Client, func(), error) {
	c, e := l.s.open(ctx)
	if e != nil {
		return nil, nil, e
	}
	return c, c.Close, nil
}
func (l *dataLease) sign(value any) string {
	raw, _ := json.Marshal(value)
	h := hmac.New(sha256.New, l.key[:])
	h.Write(raw)
	return hex.EncodeToString(h.Sum(nil))
}

// Native collectionID separates same-name recreation. Schema/identity checks
// bracket reads but cannot create a multi-request transactional snapshot.
func (l *dataLease) original(c *Client, ctx context.Context) (Collection, Receipt, error) {
	actual, r, e := c.Collection(ctx, l.object.Catalog, l.object.Name)
	if e != nil {
		return actual, r, e
	}
	primary := 0
	for _, f := range actual.Fields {
		if f.PrimaryKey {
			primary++
			if f.Type != "Int64" && f.Type != "VarChar" {
				return actual, r, contract.ErrUnsupported
			}
		}
	}
	if primary != 1 || actual.NativeID == "" {
		return actual, r, ErrProtocol
	}
	canonical, e := json.Marshal(struct {
		ID        string
		Fields    []Field
		Dynamic   bool
		AutoID    bool
		Functions json.RawMessage
	}{actual.NativeID, actual.Fields, collectionDynamicFields(actual), collectionAutoID(actual), collectionFunctions(actual)})
	if e != nil {
		return actual, r, ErrProtocol
	}
	var stable any
	if decode(canonical, &stable) != nil {
		return actual, r, ErrProtocol
	}
	canonical, e = json.Marshal(stable)
	if e != nil {
		return actual, r, ErrProtocol
	}
	digest := sha256.Sum256(canonical)
	hash := hex.EncodeToString(digest[:])
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.schemaHash == "" {
		l.schemaHash = hash
	} else if l.schemaHash != hash {
		return actual, r, contract.ErrDataConflict
	}
	return actual, r, nil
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
	l.mu.Lock()
	if l.plan != nil {
		l.plan.releaseLocked()
		l.plan = nil
	}
	clear(l.key[:])
	l.mu.Unlock()
	l.s.mu.Lock()
	delete(l.s.documents, l)
	l.s.mu.Unlock()
	close(l.done)
	return nil
}

var _ contract.DataDocumentsProvider = (*Session)(nil)
var _ contract.DataDocumentFeaturesProvider = (*Session)(nil)
