package influxdb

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

const tableReadNotice = "并发写入或相同时间戳可能造成翻页重复或遗漏；混合类型分次读取，结果不是原子快照。"
const tableExportNotice = "整表导出为有界实时读取；混合类型分次读取，超出限制或结构变化时失败。当前页和选区使用原始完整值。"

const tableFieldNotice = "字段详情来自本页已捕获的原始行；不会重新读取服务器。"

type dataLease struct {
	s                   *Session
	object              contract.ObjectRef
	mu, pageMu          sync.Mutex
	ctx                 context.Context
	cancel              context.CancelFunc
	closed, pageLost    bool
	labelBound, started bool
	label               string
	done                chan struct{}
	work                sync.WaitGroup
	slots               chan struct{}
	key                 [32]byte
	observation         uint64
	columns             []contract.StructureColumn
	rows                [][]contract.Cell
	pageReceipt         string
	deletePlan          *deletePlan
	writeBlocked        bool
}

func dataCapabilities() contract.Capabilities {
	return contract.Capabilities{Documents: true, Metadata: true, FieldChunks: true, Count: true, Export: true}
}
func (s *Session) DataDocumentCapabilities() contract.Capabilities {
	if s.language != InfluxQL {
		return contract.Capabilities{}
	}
	caps := dataCapabilities()
	caps.EditableTables = s.config.Version == 1
	return caps
}
func (s *Session) ReserveDataDocument(o contract.ObjectRef) (contract.DataDocumentLease, error) {
	if e := s.checkNamespace(o.Namespace()); e != nil {
		return nil, e
	}
	if s.language != InfluxQL || o.Kind != "table" {
		return nil, contract.ErrUnsupported
	}
	if !validIdentity(o.Name) || !validIdentity(o.Catalog) {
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
	r := contract.DataRuntime{Capabilities: l.s.DataDocumentCapabilities(), PageFailureRequiresReopen: true, NativeFieldMetadata: true,
		AdvancedLoader: l.page, RowReader: l.row, Chunk: l.chunk, CountObservation: l.count, TableMetadata: l.metadata, TableInfo: l.info,

		Exporter: l.exportRows, ExportStream: l.exportStream, ExportFormats: []string{"csv", "tsv", "json"}, ExportScopeHint: tableExportNotice,
		FilterColumns: []string{}, SortColumns: []string{"time"}, ReadScopeHint: tableReadNotice, FieldReadScopeHint: tableFieldNotice,
		ReadDescription: func(o contract.DataOptions) string {
			return "InfluxQL " + quoteIdentifier(l.object.Name) + " ORDER BY time " + dataOrder(o)
		}}
	if l.s.config.Version == 1 {
		r.PreviewEdits = l.previewDelete
		r.SubmitEdits = l.submitDelete
		r.EditKinds = []string{"delete"}
		r.PreviewEditKinds = []string{"delete"}
		r.SequentialWrites = true
		r.NativeReceipts = true
		r.MutationPresentation = deletePresentation()
		r.ReceiptPresentation = &contract.NativeWriteReceiptPresentation{Title: "InfluxDB 原始点删除回执", Hint: deleteScope, JSONLabel: "InfluxDB 点删除回执 JSON", ExportFilename: "influxdb-delete-receipt.json"}
	}
	return r
}
func (l *dataLease) SetNamespaceLabel(label string) error {
	if !validIdentity(label) {
		return ErrInvalid
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return contract.ErrRevoked
	}
	if l.labelBound || l.started {
		return ErrInvalid
	}
	l.label, l.labelBound = label, true
	return nil
}
func (l *dataLease) identity(id int64, db, name string) error {
	l.mu.Lock()
	validDatabase := db == l.object.Catalog || l.labelBound && db == l.label
	l.mu.Unlock()
	if id != l.object.ProfileID || !validDatabase || name != l.object.Name {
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
	l.started = true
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
	l.pageReceipt = ""
	if l.deletePlan != nil {
		l.deletePlan.releaseLocked()
	}
	l.label = ""
	l.mu.Unlock()
	l.s.mu.Lock()
	delete(l.s.documents, l)
	l.s.mu.Unlock()
	close(l.done)
	return nil
}

var _ contract.DataDocumentsProvider = (*Session)(nil)
var _ contract.DataDocumentFeaturesProvider = (*Session)(nil)

var _ contract.DataDocumentNamespaceLabel = (*dataLease)(nil)
