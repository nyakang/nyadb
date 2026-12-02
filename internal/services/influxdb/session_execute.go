package influxdb

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/nyakang/nyadb/internal/db/contract"
	"strconv"
	"time"
	"unicode/utf8"
)

type queryReceipt struct {
	Namespace        contract.NamespaceRef
	Document         uint64
	Language         string
	Analysis         *Receipt `json:",omitempty"`
	Current          Receipt
	Unknown          *Receipt               `json:",omitempty"`
	UnknownNamespace *contract.NamespaceRef `json:",omitempty"`
}

func (l *queryLease) Execute(ctx context.Context, namespace, source string) (contract.SQLResult, error) {
	return l.ExecuteStream(ctx, namespace, source, nil)
}
func (l *queryLease) ExecuteStream(ctx context.Context, namespace, source string, sink func(int, []contract.Column, []contract.Cell) error) (out contract.SQLResult, err error) {
	if !validQuery(source) {
		return out, ErrInvalid
	}
	n := l.s.Namespace(namespace)
	if e := l.s.checkNamespace(n); e != nil {
		return out, e
	}
	if err := l.executionLock(ctx); err != nil {
		return out, err
	}
	defer l.ops.Unlock()
	ctx, done, e := l.request(ctx)
	if e != nil {
		return out, e
	}
	defer done()
	if err = l.connect(ctx); err != nil {
		return out, err
	}
	out.AffectedRows = -1
	started := time.Now()
	defer func() { out.Duration = time.Since(started); out.SetLegacyView() }()
	receipt := Receipt{}
	var analysis *Receipt
	var ql InfluxQLResult
	var flux FluxResult
	readOnly := false
	if l.s.language == InfluxQL {
		readOnly = influxQLReadOnly(source)
	} else {
		var r Receipt
		readOnly, r, e = l.client.fluxReadOnly(ctx, source)
		analysis = &r
		// A completed parser rejection is not an execution receipt. Unsupported
		// parser forms remain potential writes; transport loss cannot be bypassed.
		if e != nil && !l.client.Alive() {
			err = e
		}
	}
	if err == nil {
		if l.unknown != nil && !readOnly {
			err = contract.ErrQueryWriteUnknown
		} else if l.s.language == InfluxQL {
			ql, receipt, err = l.client.InfluxQL(ctx, n.Catalog, source)
		} else {
			flux, receipt, err = l.client.Flux(ctx, source)
		}
	}
	nativeErr := err
	if receipt.Submitted && !readOnly && nativeErr != nil && l.unknown == nil {
		l.unknown = &queryRecovery{namespace: n, document: l.document, language: l.s.language, binding: l.s.binding, original: receipt.Clone()}
		l.client.retire()
	}
	aggregate := queryReceipt{Namespace: n, Document: l.document, Language: l.s.language, Analysis: analysis, Current: receipt}
	if l.unknown != nil {
		copy := l.unknown.original.Clone()
		scope := l.unknown.namespace
		aggregate.Unknown = &copy
		aggregate.UnknownNamespace = &scope
		out.Recovery = l.unknown
	}
	all, _ := json.Marshal(aggregate)
	out.NativeJSON = string(all)
	raw, _ := json.Marshal(receipt)
	if l.s.language == InfluxQL && len(ql.Statements) > 0 {
		for _, statement := range ql.Statements {
			original, _ := json.Marshal(statement)
			step := contract.StatementOutcome{AffectedRows: -1, SQL: source, State: "completed", NativeJSON: string(original)}
			if statement.Error != "" {
				step.State = "failed"
				step.Error = statement.Error
			}
			out.Steps = append(out.Steps, step)
		}
	} else {
		out.Steps = []contract.StatementOutcome{{AffectedRows: -1, SQL: source, State: "completed", NativeJSON: string(raw)}}
	}
	// Parsed native failures may coexist with successful result sets.
	var business *QueryError
	if nativeErr == nil || errors.As(nativeErr, &business) {
		if l.s.language == InfluxQL {
			out.Sets, e = influxQLProjection(ql)
		} else {
			out.Sets, e = fluxProjection(flux)
		}
		if e != nil {
			out.Truncated = true
			err = errors.Join(err, e)
		}
	}
	if receipt.Status != 0 {
		value := contract.Cell{Kind: contract.Text, Text: string(receipt.Body), Truncated: !receipt.ResponseComplete}
		if json.Valid(receipt.Body) {
			value.Kind = contract.JSON
		}
		if !utf8.Valid(receipt.Body) {
			value.Kind = contract.Binary
			value.Text = ""
			value.Bytes = append([]byte(nil), receipt.Body...)
		}
		if len(receipt.Body) > 1<<20 {
			value.Truncated = true
			if value.Kind == contract.Binary {
				value.Bytes = value.Bytes[:1<<20]
			} else {
				end := 1 << 20
				for end > 0 && !utf8.Valid(receipt.Body[:end]) {
					end--
				}
				value.Text = string(receipt.Body[:end])
				value.Kind = contract.Text
			}
		}
		out.Sets = append(out.Sets, contract.ResultSet{AffectedRows: -1, Columns: []contract.Column{{Name: "HTTP status", DatabaseType: "integer"}, {Name: "original response", DatabaseType: receipt.ContentType}}, Rows: [][]contract.Cell{{{Kind: contract.Integer, Text: strconv.Itoa(receipt.Status)}, value}}})
	}
	if nativeErr != nil {
		err = l.lostError(err)
		if len(out.Steps) == 1 || !receipt.ResponseComplete || l.unknown != nil && receipt.Submitted {
			step := &out.Steps[len(out.Steps)-1]
			step.State = "failed"
			step.Error = err.Error()
			if errors.Is(err, contract.ErrSQLSessionLost) {
				step.State = "interrupted"
			}
			if l.unknown != nil && receipt.Submitted && !readOnly {
				step.State = "uncertain"
			}
			if !receipt.Submitted {
				step.State = "not_started"
			}
		}
	}
	if sink != nil && (nativeErr == nil || errors.As(nativeErr, &business)) {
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
				cells := make([]contract.Cell, len(row))
				for j, c := range row {
					cells[j] = c.Clone()
				}
				if e = sink(i, append([]contract.Column(nil), set.Columns...), cells); e != nil {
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
