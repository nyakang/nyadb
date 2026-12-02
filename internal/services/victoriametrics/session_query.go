package victoriametrics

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

type queryLease struct {
	lifecycle      sync.Mutex
	s              *Session
	document       uint64
	ops, mu        sync.Mutex
	ctx            context.Context
	cancel         context.CancelFunc
	client         *Client // owned under ops
	released, lost bool
}
type queryLost struct{ cause error }

func (e *queryLost) Error() string {
	return "VictoriaMetrics document connection lost; recover explicitly without replay"
}
func (e *queryLost) Unwrap() error        { return e.cause }
func (e *queryLost) Is(target error) bool { return target == contract.ErrSQLSessionLost }

type queryReceipt struct {
	Namespace contract.NamespaceRef
	Document  uint64
	Current   Receipt
}

func (s *Session) ReserveQuery(document uint64) (contract.QueryLease, error) {
	return s.reserveQuery(document)
}

func (s *Session) reserveQuery(document uint64) (contract.QueryLease, error) {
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
func (l *queryLease) settle() {
	l.mu.Lock()
	l.released = true
	l.cancel()
	l.mu.Unlock()
	l.ops.Lock()
	if l.client != nil {
		l.client.Close()
		l.client = nil
	}
	l.ops.Unlock()
	l.s.mu.Lock()
	delete(l.s.leases, l)
	l.s.mu.Unlock()
}
func (l *queryLease) Release() {
	l.lifecycle.Lock()
	defer l.lifecycle.Unlock()
	l.settle()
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
	l.settle()
	return l.s.reserveQuery(l.document)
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
	if namespace != "" && namespace != "metrics" {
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
	projected, receipt, err := l.client.Query(ctx, Query{Expression: source})
	raw, _ := json.Marshal(receipt)
	all, _ := json.Marshal(queryReceipt{Namespace: l.s.namespace(), Document: l.document, Current: receipt})
	out.NativeJSON = string(all)
	step := contract.StatementOutcome{SQL: source, NativeJSON: string(raw), State: "completed"}
	fail := func(cause error) error {
		cause = l.lostError(cause)
		step.State = "failed"
		step.Error = cause.Error()
		if errors.Is(cause, contract.ErrSQLSessionLost) {
			step.State = "interrupted"
		}
		if !receipt.Submitted {
			step.State = "not_started"
		}
		return cause
	}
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
		original := contract.ResultSet{Columns: []contract.Column{{Name: "HTTP status", DatabaseType: "integer"}, {Name: "response", DatabaseType: "native HTTP body"}, {Name: "Content-Type", DatabaseType: "text"}}, Rows: [][]contract.Cell{{{Kind: contract.Integer, Text: strconv.Itoa(receipt.Status)}, value, {Kind: contract.Text, Text: receipt.ContentType}}}}
		if !receipt.ResponseComplete {
			original.Truncation = []string{"incomplete original HTTP response"}
		}
		out.Sets = []contract.ResultSet{original}
		if err == nil {
			var grid contract.ResultSet
			grid, err = queryProjection(projected)
			if err == nil {
				out.Sets = append([]contract.ResultSet{grid}, out.Sets...)
			}
		}
	}
	if err == nil && sink != nil {
		for index, set := range out.Sets {
			if err = ctx.Err(); err != nil {
				break
			}
			if err = sink(index, append([]contract.Column(nil), set.Columns...), nil); err != nil {
				break
			}
			for _, row := range set.Rows {
				if err = ctx.Err(); err != nil {
					break
				}
				cells := make([]contract.Cell, len(row))
				for i, c := range row {
					cells[i] = c.Clone()
				}
				if err = sink(index, append([]contract.Column(nil), set.Columns...), cells); err != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
	}
	if err != nil {
		err = fail(err)
	}
	out.Steps = []contract.StatementOutcome{step}
	return out, err
}
func queryProjection(p Result) (contract.ResultSet, error) {
	if len(p.Rows) > 10000 || len(p.Columns) > 256 || len(p.Rows)*len(p.Columns) > 1<<20 {
		return contract.ResultSet{}, ErrBounds
	}
	set := contract.ResultSet{Columns: make([]contract.Column, len(p.Columns)), Rows: make([][]contract.Cell, len(p.Rows))}
	for i, col := range p.Columns {
		set.Columns[i] = contract.Column{Name: col.Name, DatabaseType: col.Kind, Nullable: col.Kind == "label" || col.Kind == "metric_name"}
	}
	for i, row := range p.Rows {
		cells := make([]contract.Cell, len(row))
		for j, value := range row {
			cell := contract.Cell{Kind: contract.Null}
			switch v := value.(type) {
			case nil:
			case json.Number:
				cell = contract.Cell{Kind: contract.Decimal, Text: string(v)}
			case string:
				cell = contract.Cell{Kind: contract.Text, Text: v}
			default:
				return contract.ResultSet{}, ErrProtocol
			}
			if len(cell.Text) > 1<<20 {
				return contract.ResultSet{}, ErrBounds
			}
			cells[j] = cell
		}
		set.Rows[i] = cells
	}
	return set, nil
}

var _ contract.QueryLeaseStatus = (*queryLease)(nil)
