package dynamodb

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type queryReceipt struct {
	Namespace contract.NamespaceRef
	Document  uint64
	Language  string
	Current   ExecutionResult
	Unknown   *Receipt `json:",omitempty"`
}

func (l *queryLease) Execute(ctx context.Context, namespace, source string) (contract.SQLResult, error) {
	return l.ExecuteStream(ctx, namespace, source, nil)
}
func (l *queryLease) ExecuteStream(ctx context.Context, namespace, source string, sink func(int, []contract.Column, []contract.Cell) error) (out contract.SQLResult, err error) {
	statement, e := ParseStatement(source)
	if e != nil {
		return out, e
	}
	if namespace != "" && namespace != l.s.config.Region {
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
	result := ExecutionResult{ReadOnly: statement.ReadOnly(), AffectedRows: -1}
	if l.unknown != nil && !statement.ReadOnly() {
		err = contract.ErrQueryWriteUnknown
	} else if err = l.connect(ctx); err == nil {
		result, err = l.client.ExecuteStatement(ctx, source, 10000)
	}
	nativeErr := err
	for _, r := range result.Receipts {
		if r.WriteOutcomeUnknown && l.unknown == nil {
			l.s.mu.Lock()
			trust := l.s.tlsConfig
			l.s.mu.Unlock()
			l.unknown = &queryRecovery{namespace: l.s.Namespace(""), document: l.document, binding: l.s.binding, trust: trust, original: r.Clone()}
		}
	}
	aggregate := queryReceipt{Namespace: l.s.Namespace(""), Document: l.document, Language: "dynamodb", Current: result}
	if l.unknown != nil {
		original := l.unknown.original.Clone()
		aggregate.Unknown = &original
		out.Recovery = l.unknown
	}
	raw, _ := json.Marshal(aggregate)
	out.NativeJSON = string(raw)
	raw, _ = json.Marshal(result)
	step := contract.StatementOutcome{SQL: source, State: "completed", AffectedRows: result.AffectedRows, NativeJSON: string(raw)}
	out.AffectedRows = result.AffectedRows
	out.Truncated = result.Incomplete
	if nativeErr == nil {
		if len(result.Documents) > 0 {
			set, e := projectDocuments(result.Documents)
			if e != nil {
				err = e
				out.Truncated = true
				step.Warning = e.Error()
			} else {
				out.Sets = append(out.Sets, set)
				out.Truncated = out.Truncated || len(set.Truncation) > 0
			}
		}
		if result.Incomplete {
			step.Warning = "Native result is incomplete; original continuation receipts retained"
		}
	} else {
		err = l.lostError(err)
		step.State = "failed"
		step.Error = err.Error()
		if errors.Is(err, contract.ErrSQLSessionLost) {
			step.State = "interrupted"
		}
		submitted := false
		for _, r := range result.Receipts {
			if r.Submitted && (statement.ReadOnly() || !ReadOnly(r.Request)) {
				submitted = true
			}
			if r.WriteOutcomeUnknown {
				step.State = "uncertain"
			}
		}
		if !submitted {
			step.State = "not_started"
		}
	}
	// The display is bounded; NativeJSON remains the complete original evidence.
	if len(result.Receipts) > 0 {
		set := contract.ResultSet{AffectedRows: -1, Columns: []contract.Column{{Name: "operation", DatabaseType: "text"}, {Name: "HTTP status", DatabaseType: "integer"}, {Name: "original response", DatabaseType: "native JSON"}}}
		for _, r := range result.Receipts {
			cell := receiptCell(r)
			set.Rows = append(set.Rows, []contract.Cell{{Kind: contract.Text, Text: r.Request.Operation}, {Kind: contract.Integer, Text: strconv.Itoa(r.Status)}, cell})
			out.Truncated = out.Truncated || cell.Truncated
		}
		out.Sets = append(out.Sets, set)
	}
	out.Steps = []contract.StatementOutcome{step}
	if sink != nil && nativeErr == nil && err == nil {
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
			err = e
		} // A display failure cannot change the observed native write outcome.
	}
	return out, err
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
func receiptCell(r Receipt) contract.Cell {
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
func documentCell(v any) (contract.Cell, error) {
	native, e := documentValue(v, 0)
	if e != nil {
		return contract.Cell{}, e
	}
	m, ok := native.(map[string]any)
	if !ok {
		return contract.Cell{}, ErrProtocol
	}
	c := contract.Cell{}
	for kind, value := range m {
		switch kind {
		case "S":
			c.Kind = contract.Text
			c.Text = value.(string)
		case "N":
			c.Kind = contract.Integer
			c.Text = value.(string)
			if strings.ContainsAny(c.Text, ".eE") {
				c.Kind = contract.Decimal
			}
		case "B":
			c.Kind = contract.Binary
			c.Bytes, e = base64.StdEncoding.Strict().DecodeString(value.(string))
			if e != nil {
				return c, e
			}
		case "BOOL":
			c.Kind = contract.Boolean
			c.Text = strconv.FormatBool(value.(bool))
		case "NULL":
			c.Kind = contract.Null
		default:
			c.Kind = contract.JSON
			raw, e := json.Marshal(v)
			if e != nil {
				return c, e
			}
			c.Text = string(raw)
		}
	}
	return boundedCell(c), nil
}
func projectDocuments(docs []json.RawMessage) (contract.ResultSet, error) {
	set := contract.ResultSet{AffectedRows: -1}
	names := map[string]bool{}
	rows := make([]map[string]any, len(docs))
	for i, raw := range docs {
		if decodeNativeJSON(raw, &rows[i], DocumentLimit) != nil || rows[i] == nil {
			return set, ErrProtocol
		}
		for name := range rows[i] {
			names[name] = true
		}
		if len(names) > 256 {
			return set, ErrBounds
		}
	}
	columns := make([]string, 0, len(names))
	for name := range names {
		columns = append(columns, name)
	}
	sort.Strings(columns)
	for _, name := range columns {
		set.Columns = append(set.Columns, contract.Column{Name: name, DatabaseType: "native", Nullable: true})
	}
	truncated := false
	for _, row := range rows {
		cells := make([]contract.Cell, len(columns))
		for i, name := range columns {
			c, e := documentCell(row[name])
			if e != nil {
				return set, e
			}
			cells[i] = c
			truncated = truncated || c.Truncated
		}
		set.Rows = append(set.Rows, cells)
	}
	if truncated {
		set.Truncation = []string{"Display cell exceeds 1 MiB; original receipt retained"}
	}
	return set, nil
}
