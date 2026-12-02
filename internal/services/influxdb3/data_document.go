package influxdb3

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

const tableReadNotice = "每页独立读取当前表；并发写入或相同时间戳可能使翻页重复或遗漏行。"
const tableExportNotice = "完整导出读取一次原生表查询；超出读取限制时失败，不导出截断结果。当前页和选区使用本页原始完整值。"

const tableFieldNotice = "字段详情来自本页已捕获的原始行；不会重新读取服务器。"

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
	observation      uint64
	columns          []contract.StructureColumn
	rows             [][]contract.Cell
	pageReceipt      Receipt
}

func dataCapabilities() contract.Capabilities {
	return contract.Capabilities{Documents: true, Metadata: true, FieldChunks: true, Count: true, Export: true}
}
func (s *Session) DataDocumentCapabilities() contract.Capabilities { return dataCapabilities() }
func (s *Session) ReserveDataDocument(o contract.ObjectRef) (contract.DataDocumentLease, error) {
	if e := s.checkNamespace(o.Namespace()); e != nil {
		return nil, e
	}
	if o.Kind != "table" {
		return nil, contract.ErrUnsupported
	}
	if !validIdentity(o.Name) {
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
	if s.documents == nil {
		s.documents = map[*dataLease]bool{}
	}
	l.ctx, l.cancel = context.WithCancel(s.ctx)
	s.documents[l] = true
	return l, nil
}
func (l *dataLease) Runtime() contract.DataRuntime {
	return contract.DataRuntime{Capabilities: dataCapabilities(), PageFailureRequiresReopen: true, NativeFieldMetadata: true,
		AdvancedLoader: l.page, RowReader: l.row, Chunk: l.chunk, CountObservation: l.count, TableMetadata: l.metadata, TableInfo: l.info,

		Exporter: l.exportRows, ExportStream: l.exportStream, ExportFormats: []string{"csv", "tsv", "json"}, ExportScopeHint: tableExportNotice,
		FilterColumns: []string{}, SortColumns: []string{}, ReadScopeHint: tableReadNotice, FieldReadScopeHint: tableFieldNotice,
		ReadDescription: func(contract.DataOptions) string {
			return "SELECT * FROM " + quoteIdentifier(l.object.Schema) + "." + quoteIdentifier(l.object.Name) + " ORDER BY \"time\" DESC"
		}}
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
	child, parentDone, e := l.s.request(child)
	finish := func() { stop(); cancel(); <-l.slots; l.work.Done() }
	if e != nil {
		finish()
		return nil, nil, e
	}
	return child, func() { parentDone(); finish() }, nil
}
func (l *dataLease) sign(v any) string {
	raw, _ := json.Marshal(v)
	h := hmac.New(sha256.New, l.key[:])
	h.Write(raw)
	return hex.EncodeToString(h.Sum(nil))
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
	l.columns = nil
	l.rows = nil
	l.pageReceipt = Receipt{}
	l.mu.Unlock()
	l.s.mu.Lock()
	delete(l.s.documents, l)
	l.s.mu.Unlock()
	close(l.done)
	return nil
}

var _ contract.DataDocumentsProvider = (*Session)(nil)
var _ contract.DataDocumentFeaturesProvider = (*Session)(nil)
