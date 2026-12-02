package milvus

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type queryReceipt struct {
	Namespace        contract.NamespaceRef
	Document         uint64
	Language         string
	Current          Receipt
	Unknown          *Receipt               `json:",omitempty"`
	UnknownNamespace *contract.NamespaceRef `json:",omitempty"`
}

func (l *queryLease) Execute(ctx context.Context, namespace, source string) (contract.SQLResult, error) {
	return l.ExecuteStream(ctx, namespace, source, nil)
}
func (l *queryLease) ExecuteStream(ctx context.Context, namespace, source string, sink func(int, []contract.Column, []contract.Cell) error) (out contract.SQLResult, err error) {
	r, e := ParseRequest(source)
	if e != nil {
		return out, e
	}
	// The tree selection is presentation only. Never inject it into native JSON.
	if namespace != "" && !validName(namespace) {
		return out, ErrInvalid
	}
	if e = l.executionLock(ctx); e != nil {
		return out, e
	}
	defer l.ops.Unlock()
	ctx, done, e := l.request(ctx)
	if e != nil {
		return out, e
	}
	defer done()
	out.AffectedRows = -1
	started := time.Now()
	defer func() { out.Duration = time.Since(started); out.SetLegacyView() }()
	receipt := Receipt{Request: r.Clone()}
	read := ReadOnly(r)
	if l.unknown != nil && !read {
		err = contract.ErrQueryWriteUnknown
	} else if err = l.connect(ctx); err == nil {
		receipt, err = l.client.Do(ctx, r)
	}
	nativeErr := err
	scope := requestScope(l.s.profileID, r)
	if receipt.WriteOutcomeUnknown && l.unknown == nil {
		l.unknown = &queryRecovery{namespace: scope, document: l.document, binding: l.s.binding, original: receipt.Clone()}
	}
	aggregate := queryReceipt{Namespace: scope, Document: l.document, Language: "milvus", Current: receipt.Clone()}
	if l.unknown != nil {
		original := l.unknown.original.Clone()
		n := l.unknown.namespace
		aggregate.Unknown = &original
		aggregate.UnknownNamespace = &n
		out.Recovery = l.unknown
	}
	raw, _ := json.Marshal(aggregate)
	out.NativeJSON = string(raw)
	raw, _ = json.Marshal(receipt)
	step := contract.StatementOutcome{SQL: source, State: "completed", AffectedRows: -1, NativeJSON: string(raw)}
	if nativeErr == nil {
		projected, e := Project(receipt)
		if e == nil {
			out.Sets, e = projectQuery(projected)
		}
		if e != nil {
			err = e
			out.Truncated = true
		}
	}
	if receipt.Status != 0 {
		cell := originalCell(receipt)
		out.Sets = append(out.Sets, contract.ResultSet{AffectedRows: -1, Columns: []contract.Column{{Name: "HTTP status", DatabaseType: "integer"}, {Name: "original response", DatabaseType: receipt.ContentType}}, Rows: [][]contract.Cell{{{Kind: contract.Integer, Text: strconv.Itoa(receipt.Status)}, cell}}})
		if cell.Truncated {
			out.Truncated = true
		}
	}
	if err != nil {
		err = l.lostError(err)
		step.State = "failed"
		step.Error = err.Error()
		if errors.Is(err, contract.ErrSQLSessionLost) {
			step.State = "interrupted"
		}
		if receipt.WriteOutcomeUnknown {
			step.State = "uncertain"
		}
		if !receipt.Submitted {
			step.State = "not_started"
		}
	}
	out.Steps = []contract.StatementOutcome{step}
	if sink != nil && nativeErr == nil {
		for i, set := range out.Sets {
			if e = ctx.Err(); e != nil {
				break
			}
			if e = sink(i, append([]contract.Column(nil), set.Columns...), nil); e != nil {
				break
			}
			for _, row := range set.Rows {
				if e = ctx.Err(); e != nil {
					break
				}
				copied := make([]contract.Cell, len(row))
				for j, c := range row {
					copied[j] = c.Clone()
				}
				if e = sink(i, append([]contract.Column(nil), set.Columns...), copied); e != nil {
					break
				}
			}
			if e != nil {
				break
			}
		}
		if e != nil {
			err = errors.Join(err, e)
		}
	}
	return out, err
}
func originalCell(r Receipt) contract.Cell {
	c := contract.Cell{Kind: contract.Text, Text: string(r.Body), Truncated: !r.ResponseComplete}
	if json.Valid(r.Body) {
		c.Kind = contract.JSON
	}
	if !utf8.Valid(r.Body) {
		c.Kind = contract.Binary
		c.Text = ""
		c.Bytes = append([]byte(nil), r.Body...)
	}
	return boundedCell(c)
}
func boundedCell(c contract.Cell) contract.Cell {
	const limit = 1 << 20
	if len(c.Bytes) > limit {
		c.Bytes = c.Bytes[:limit]
		c.Truncated = true
	}
	if len(c.Text) > limit {
		end := limit
		for end > 0 && !utf8.ValidString(c.Text[:end]) {
			end--
		}
		c.Text = c.Text[:end]
		c.Kind = contract.Text
		c.Truncated = true
	}
	return c
}
func queryCell(value any) (contract.Cell, error) {
	c := contract.Cell{}
	switch v := value.(type) {
	case nil:
		c.Kind = contract.Null
	case bool:
		c.Kind = contract.Boolean
		c.Text = strconv.FormatBool(v)
	case string:
		c.Kind = contract.Text
		c.Text = v
	case json.Number:
		c.Kind = contract.Integer
		if strings.ContainsAny(v.String(), ".eE") {
			c.Kind = contract.Decimal
		}
		c.Text = v.String()
	default:
		raw, e := json.Marshal(v)
		if e != nil {
			return c, ErrProtocol
		}
		c.Kind = contract.JSON
		c.Text = string(raw)
	}
	return boundedCell(c), nil
}
func projectQuery(p Projection) ([]contract.ResultSet, error) {
	if len(p.Columns) > 256 || len(p.Rows) > 10000 {
		return nil, ErrBounds
	}
	set := contract.ResultSet{AffectedRows: -1, Columns: make([]contract.Column, len(p.Columns)), Rows: make([][]contract.Cell, len(p.Rows))}
	for i, n := range p.Columns {
		set.Columns[i] = contract.Column{Name: n, DatabaseType: "native", Nullable: true}
	}
	truncated := false
	for i, row := range p.Rows {
		if len(row) != len(p.Columns) {
			return nil, ErrProtocol
		}
		set.Rows[i] = make([]contract.Cell, len(row))
		for j, v := range row {
			c, e := queryCell(v)
			if e != nil {
				return nil, e
			}
			set.Rows[i][j] = c
			truncated = truncated || c.Truncated
		}
	}
	if truncated {
		set.Truncation = []string{"Milvus display cell exceeds 1 MiB; original receipt retained"}
	}
	return []contract.ResultSet{set}, nil
}
