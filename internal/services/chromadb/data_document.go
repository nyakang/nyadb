package chromadb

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
	s                *Session
	object           contract.ObjectRef
	mu, pageMu       sync.Mutex
	ctx              context.Context
	cancel           context.CancelFunc
	closed, pageLost bool
	done             chan struct{}
	work             sync.WaitGroup
	slots            chan struct{}
	key              [32]byte
}

func dataCapabilities() contract.Capabilities {
	return contract.Capabilities{Documents: true, Metadata: true, Count: true, FieldChunks: true, Export: true, JSONL: true}
}
func (s *Session) DataDocumentCapabilities() contract.Capabilities { return dataCapabilities() }
func (s *Session) ReserveDataDocument(o contract.ObjectRef) (contract.DataDocumentLease, error) {
	if e := s.checkNamespace(o.Namespace()); e != nil {
		return nil, e
	}
	if o.Kind != "collection" || !validUUID(o.Name) {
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
		AdvancedLoader: l.page, RowReader: l.row, Chunk: l.chunk, CountObservation: l.count, TableMetadata: l.metadata, TableInfo: l.info, Exporter: l.exportRows, JSONL: l.jsonl,
		Selector:      contract.DataSelector{Dialect: "chromadb", Column: "metadata", Mode: "chromadb_where", Validate: validateDataSelector},
		FilterColumns: []string{}, SortColumns: []string{}, ExportFormats: []string{"csv", "tsv", "json", "jsonl", "xml", "html", "xlsx"},
		ReadDescription: func(contract.DataOptions) string { return "POST " + l.path() + "/get" }, ReadScopeHint: "实时分页可能重复或遗漏记录；表格导出使用当前过滤，完整 JSONL 与计数覆盖整个集合。", FieldReadScopeHint: "字段续读校验原始记录；记录变化时请重新加载页面。"}
}
func (l *dataLease) path() string {
	return "/api/v2/tenants/" + pathPart(l.object.Catalog) + "/databases/" + pathPart(l.object.Schema) + "/collections/" + l.object.Name
}
func (l *dataLease) identity(id int64, db, name string) error {
	if id != l.object.ProfileID || db != l.object.Schema || name != l.object.Name {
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
func (l *dataLease) original(c *Client, ctx context.Context) (Collection, Receipt, error) {
	rows, e := allCollections(ctx, c)
	if e != nil {
		return Collection{}, Receipt{}, e
	}
	for _, row := range rows {
		if row.ID == l.object.Name {
			actual, r, e := c.Collection(ctx, row.Name)
			if e != nil {
				return actual, r, e
			}
			if actual.ID != l.object.Name {
				return actual, r, ErrIdentity
			}
			return actual, r, nil
		}
	}
	return Collection{}, Receipt{}, ErrIdentity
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
