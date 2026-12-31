package jdbcsession

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/jdbcplugin"
)

const maxSource = 8 << 20

// Execute has already validated the exact six keys and rejected duplicate
// fields and error envelopes. Pointers distinguish zero values from null.
func project(raw json.RawMessage) (contract.ResultSet, error) {
	var result struct {
		Columns   []*string
		Rows      [][]json.RawMessage
		Affected  *int64            `json:"affected_rows"`
		Millis    *int64            `json:"execution_time_ms"`
		Large     []json.RawMessage `json:"large_value_cells"`
		Truncated *bool
	}
	var set contract.ResultSet
	if json.Unmarshal(raw, &result) != nil || result.Columns == nil || len(result.Columns) > 10000 || result.Rows == nil || len(result.Rows) > 10000 || result.Large == nil || len(result.Large) != 0 || result.Affected == nil || *result.Affected < 0 || result.Millis == nil || *result.Millis < 0 || result.Truncated == nil || len(result.Columns) > 0 && *result.Affected != 0 || len(result.Columns) == 0 && (len(result.Rows) > 0 || *result.Truncated) {
		return set, jdbcplugin.ErrProtocol
	}
	set.AffectedRows = *result.Affected
	if *result.Truncated {
		set.Truncation = []string{"native_rows"}
	}
	for _, name := range result.Columns {
		if name == nil {
			return set, jdbcplugin.ErrProtocol
		}
		set.Columns = append(set.Columns, contract.Column{Name: *name})
	}
	for _, rawRow := range result.Rows {
		if len(rawRow) != len(set.Columns) {
			return set, jdbcplugin.ErrProtocol
		}
		row := make([]contract.Cell, len(rawRow))
		for i, v := range rawRow {
			cell := &row[i]
			switch v[0] {
			case 'n':
				cell.Kind = contract.Null
			case '"':
				cell.Kind = contract.Text
				if json.Unmarshal(v, &cell.Text) != nil {
					return set, jdbcplugin.ErrProtocol
				}
			case 't', 'f':
				cell.Kind, cell.Text = contract.Boolean, string(v)
			case '{', '[':
				cell.Kind, cell.Text = contract.JSON, string(v)
			default:
				cell.Kind, cell.Text = contract.Integer, string(v)
				if strings.ContainsAny(cell.Text, ".eE") {
					cell.Kind = contract.Decimal
				}
			}
		}
		set.Rows = append(set.Rows, row)
	}
	return set, nil
}

// Called under ops. A successful acknowledgement can race cancellation.
// Preserve it and stop the batch even when the caller has already cancelled.
func (q *lease) run(ctx context.Context, schema, sql string) (*contract.ResultSet, jdbcplugin.Receipt, error) {
	r := q.runtime.Load()
	receipt, err := r.Client.Execute(ctx, jdbcplugin.Query{SQL: sql, Schema: schema, MaxRows: 10000, TimeoutSeconds: q.s.options.QueryTimeoutSeconds})
	var set *contract.ResultSet
	if receipt.ExecutorAcknowledged && !receipt.RemoteFailure && receipt.Diagnostic == nil {
		decoded, decodeErr := project(receipt.Result)
		if decodeErr != nil {
			_ = r.Close()
			err = errors.Join(err, decodeErr)
		} else {
			set = &decoded
		}
	}
	if !r.Client.Alive() || errors.Is(err, jdbcplugin.ErrLost) || errors.Is(err, jdbcplugin.ErrClosed) {
		q.lost.Store(true)
		err = errors.Join(contract.ErrSQLSessionLost, err)
	}
	if set == nil && err == nil {
		err = jdbcplugin.ErrProtocol
	}
	return set, receipt, err
}

func (q *lease) ExecuteFile(ctx context.Context, schema string, reader io.Reader) (contract.SQLResult, error) {
	if reader == nil {
		return contract.SQLResult{}, connections.ErrInvalid
	}
	source, err := io.ReadAll(io.LimitReader(reader, maxSource+1))
	if err != nil {
		return contract.SQLResult{}, errors.New("cannot read JDBC SQL file")
	}
	return q.Execute(ctx, schema, string(source))
}

func (q *lease) Execute(ctx context.Context, schema, source string) (contract.SQLResult, error) {
	return q.ExecuteStream(ctx, schema, source, nil)
}

func (q *lease) ExecuteStream(ctx context.Context, schema, source string, sink func(int, []contract.Column, []contract.Cell) error) (out contract.SQLResult, err error) {
	if len(source) > maxSource || !utf8.ValidString(source) || strings.ContainsRune(source, 0) || schema != "" && !q.s.options.ValidSchema(schema) {
		return out, connections.ErrInvalid
	}
	parts, err := sqltext.SplitPortable(strings.TrimPrefix(source, "\ufeff"))
	if err != nil || len(parts) == 0 {
		return out, connections.ErrInvalid
	}
	q.ops.Lock()
	defer q.ops.Unlock()
	child, done := q.request(ctx)
	defer done()
	if err = q.connect(child); err != nil {
		return out, err
	}
	// JDBC ignores an empty schema on this endpoint. Never issue SQL
	// against a previously selected named schema when the default is requested.
	if label := q.s.options.DefaultSchemaLabel; label != "" {
		if schema == label {
			if q.namedSchema {
				return out, contract.ErrUnsupported
			}
			schema = ""
		} else if schema != "" {
			q.namedSchema = true
		}
	}
	if schema != "" && q.s.options.UseSQL != nil {
		used, _, e := q.run(child, "", q.s.options.UseSQL(schema))
		if e != nil {
			return out, e
		}
		if len(used.Rows) != 1 || len(used.Columns) < 1 || used.Rows[0][0].Kind != contract.Boolean || used.Rows[0][0].Text != "true" {
			return out, jdbcplugin.ErrProtocol
		}
		schema = ""
	}
	started := time.Now()
	var receipts []json.RawMessage
	defer func() {
		out.Duration = time.Since(started)
		out.SetLegacyView()
		if len(receipts) > 0 {
			raw, _ := json.Marshal(receipts)
			out.NativeJSON = string(raw)
		}
	}()
	native, preview := 0, 16<<20
	for _, sql := range parts {
		if child.Err() != nil {
			return out, child.Err()
		}
		if native >= 32<<20 {
			return out, jdbcplugin.ErrLimit
		}
		set, receipt, e := q.run(child, schema, sql)
		step := contract.StatementOutcome{SQL: sql, State: "completed"}
		if set == nil {
			step.State, step.Error = "failed", e.Error()
			if receipt.Dispatched && (!receipt.ExecutorAcknowledged || errors.Is(e, contract.ErrSQLSessionLost)) {
				step.State = "unknown"
			}
			out.Steps = append(out.Steps, step)
			return out, e
		}
		raw := receipt.OriginalResponse()
		receipts = append(receipts, raw)
		native += len(raw)
		step.AffectedRows = set.AffectedRows
		out.AffectedRows += set.AffectedRows
		out.Steps = append(out.Steps, step)
		rows := set.Rows
		set.Rows = nil
		for _, row := range rows {
			if sink != nil {
				if sendErr := sink(len(out.Sets), append([]contract.Column(nil), set.Columns...), append([]contract.Cell(nil), row...)); sendErr != nil {
					out.Sets = append(out.Sets, *set)
					return out, errors.Join(sendErr, e)
				}
			}
			for _, v := range row {
				preview -= 64 + len(v.Text)
			}
			if preview >= 0 {
				set.Rows = append(set.Rows, row)
			}
		}
		if len(rows) > len(set.Rows) {
			set.Truncation = append(set.Truncation, "preview_bytes")
		}
		out.Sets = append(out.Sets, *set)
		if e != nil {
			return out, e
		}
	}
	return out, nil
}

var _ contract.QueryFileLease = (*lease)(nil)
