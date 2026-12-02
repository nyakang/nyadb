package chromadb

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
)

var ErrWriteUnknown = contract.ErrQueryWriteUnknown

type queryLease struct {
	lifecycle      sync.Mutex
	s              *Session
	document       uint64
	ops, mu        sync.Mutex
	ctx            context.Context
	cancel         context.CancelFunc
	client         *Client // owned under ops
	released, lost bool
	unknown        *Receipt // owned under ops; copied to an explicit replacement
}
type queryLost struct{ cause error }

func (e *queryLost) Error() string {
	return "ChromaDB document connection lost; recover explicitly without replay"
}
func (e *queryLost) Unwrap() error        { return e.cause }
func (e *queryLost) Is(target error) bool { return target == contract.ErrSQLSessionLost }

type queryReceipt struct {
	Namespace contract.NamespaceRef
	Document  uint64
	Current   Receipt
	Unknown   *Receipt `json:",omitempty"`
}

func (s *Session) ReserveQuery(document uint64) (contract.QueryLease, error) {
	return s.reserveQuery(document, nil)
}

func (s *Session) reserveQuery(document uint64, unknown *Receipt) (contract.QueryLease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, contract.ErrRevoked
	}
	if document == 0 {
		return nil, ErrInvalid
	}
	if len(s.leases) >= 32 {
		return nil, contract.ErrSQLSessionLimit
	}
	for l := range s.leases {
		if l.document == document {
			return nil, ErrInvalid
		}
	}
	ctx, cancel := context.WithCancel(s.ctx)
	l := &queryLease{s: s, document: document, ctx: ctx, cancel: cancel}
	if unknown != nil {
		copy := unknown.Clone()
		l.unknown = &copy
	}
	s.leases[l] = true
	return l, nil
}
func (l *queryLease) CheckQueryLease() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.released || !l.s.Alive() {
		return contract.ErrRevoked
	}
	if l.lost {
		return contract.ErrSQLSessionLost
	}
	return nil
}
func (l *queryLease) settle(keepUnknown bool) *Receipt {
	l.mu.Lock()
	l.released = true
	l.cancel()
	l.mu.Unlock()
	l.ops.Lock()
	if l.client != nil {
		l.client.Close()
		l.client = nil
	}
	var saved *Receipt
	if keepUnknown && l.unknown != nil {
		copy := l.unknown.Clone()
		saved = &copy
	}
	l.unknown = nil
	l.ops.Unlock()
	l.s.mu.Lock()
	delete(l.s.leases, l)
	l.s.mu.Unlock()
	return saved
}
func (l *queryLease) Release() {
	l.lifecycle.Lock()
	defer l.lifecycle.Unlock()
	l.settle(false)
}
func (l *queryLease) Replace() (contract.QueryLease, error) {
	l.lifecycle.Lock()
	defer l.lifecycle.Unlock()
	l.mu.Lock()
	released := l.released
	l.mu.Unlock()
	if released {
		return nil, contract.ErrRevoked
	}
	saved := l.settle(true)
	return l.s.reserveQuery(l.document, saved)
}
func (l *queryLease) request(ctx context.Context) (context.Context, func(), error) {
	if err := l.CheckQueryLease(); err != nil {
		return nil, nil, err
	}
	child, done, err := l.s.request(ctx)
	if err != nil {
		return nil, nil, err
	}
	child, cancel := context.WithCancel(child)
	stop := context.AfterFunc(l.ctx, cancel)
	if l.ctx.Err() != nil {
		stop()
		cancel()
		done()
		return nil, nil, contract.ErrRevoked
	}
	return child, func() { stop(); cancel(); done() }, nil
}
func (l *queryLease) lostError(err error) error {
	if errors.Is(err, ErrRetired) || errors.Is(err, contract.ErrRevoked) || l.client != nil && !l.client.Alive() {
		l.mu.Lock()
		l.lost = true
		l.mu.Unlock()
		return &queryLost{cause: err}
	}
	return err
}
func (l *queryLease) connect(ctx context.Context) error {
	if l.client != nil {
		return nil
	}
	c, err := l.s.open(ctx)
	if err != nil {
		return l.lostError(err)
	}
	l.client = c
	return nil
}
func (l *queryLease) Preconnect(ctx context.Context) error {
	if !l.ops.TryLock() {
		return ErrBusy
	}
	defer l.ops.Unlock()
	ctx, done, err := l.request(ctx)
	if err != nil {
		return err
	}
	defer done()
	return l.connect(ctx)
}
func (l *queryLease) Execute(ctx context.Context, namespace, source string) (contract.SQLResult, error) {
	return l.ExecuteStream(ctx, namespace, source, nil)
}
func (l *queryLease) ExecuteStream(ctx context.Context, namespace, source string, sink func(int, []contract.Column, []contract.Cell) error) (out contract.SQLResult, err error) {
	r, err := ParseRequest(source)
	if err != nil {
		return out, err
	}
	if namespace != "" && namespace != l.s.config.Database {
		return out, ErrInvalid
	}
	if !l.ops.TryLock() {
		return out, ErrBusy
	}
	defer l.ops.Unlock()
	ctx, done, err := l.request(ctx)
	if err != nil {
		return out, err
	}
	defer done()
	if err = l.connect(ctx); err != nil {
		return out, err
	}
	start := time.Now()
	defer func() { out.Duration = time.Since(start); out.SetLegacyView() }()
	receipt := Receipt{Request: r.Clone()}
	if l.unknown != nil && !l.client.readOnly(r) {
		err = ErrWriteUnknown
	} else {
		receipt, err = l.client.Do(ctx, r)
	}
	if receipt.WriteOutcomeUnknown && l.unknown == nil {
		copy := receipt.Clone()
		l.unknown = &copy
	}
	raw, _ := json.Marshal(receipt)
	all, _ := json.Marshal(queryReceipt{Namespace: l.s.namespace(), Document: l.document, Current: receipt, Unknown: l.unknown})
	out.NativeJSON = string(all)
	if l.unknown != nil {
		out.Recovery = &queryRecovery{namespace: l.s.namespace(), document: l.document, endpoint: l.s.config.Endpoint, securityBinding: l.s.securityBinding, unknown: l.unknown.Clone()}
	}
	step := contract.StatementOutcome{SQL: r.Method + " " + r.Path, NativeJSON: string(raw), State: "completed"}
	if receipt.Status == 202 {
		step.State = contract.StatementEnqueued
	}
	if err != nil {
		err = l.lostError(err)
		step.State = "failed"
		if errors.Is(err, contract.ErrSQLSessionLost) {
			step.State = "interrupted"
		}
		if receipt.WriteOutcomeUnknown {
			step.State = "uncertain"
		}
		step.Error = err.Error()
		if !receipt.Submitted {
			step.State = "not_started"
		}
	}
	out.Steps = []contract.StatementOutcome{step}
	if receipt.Status != 0 {
		kind := contract.Text
		if json.Valid(receipt.Body) {
			kind = contract.JSON
		}
		value := contract.Cell{Kind: kind, Text: string(receipt.Body), Truncated: !receipt.ResponseComplete}
		if !utf8.Valid(receipt.Body) {
			value.Kind = contract.Binary
			value.Text = ""
			value.Bytes = append([]byte(nil), receipt.Body...)
		}
		set := contract.ResultSet{Columns: []contract.Column{{Name: "HTTP status", DatabaseType: "integer"}, {Name: "response", DatabaseType: "native HTTP body"}, {Name: "Content-Type", DatabaseType: "text"}}, Rows: [][]contract.Cell{{{Kind: contract.Integer, Text: strconv.Itoa(receipt.Status)}, value, {Kind: contract.Text, Text: receipt.ContentType}}}}
		if !receipt.ResponseComplete {
			set.Truncation = []string{"incomplete original HTTP response"}
		}
		out.Sets = []contract.ResultSet{set}
		if err == nil && l.client.readOnly(r) {
			var rows []contract.ResultSet
			rows, err = recordProjection(r, receipt)
			if err == nil {
				out.Sets = append(rows, out.Sets...)
			} else {
				out.Steps[0].State = "failed"
				out.Steps[0].Error = err.Error()
			}
		}
	}
	if err == nil && sink != nil {
		for index, set := range out.Sets {
			for _, row := range set.Rows {
				cells := make([]contract.Cell, len(row))
				for i, cell := range row {
					cells[i] = cell.Clone()
				}
				if err = sink(index, append([]contract.Column(nil), set.Columns...), cells); err != nil {
					return out, err
				}
			}
		}
	}
	return out, err
}

var _ contract.QueryLeaseStatus = (*queryLease)(nil)
