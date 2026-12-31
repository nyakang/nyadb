package agentbridge

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type transactionReceipt struct {
	Begin, Commit, Rollback Receipt
	Statements              []Receipt
}

func acknowledged(r Receipt) bool {
	var body struct {
		OK bool `json:"ok"`
	}
	return r.Dispatched && r.ExecutorAcknowledged && r.RemoteError == nil && json.Unmarshal(r.Result, &body) == nil && body.OK
}

// ExecuteGridTransaction runs one validated SQL statement per edit on a fresh
// dedicated session. The adapter retains ownership and closes it on every exit.
// Only the original COMMIT response can confirm the batch.
func ExecuteGridTransaction(ctx context.Context, tx *Session, edits []contract.DataEdit, statements []string, timeout int, alive func() bool) (out *contract.DataEditResult, err error) {
	out = &contract.DataEditResult{RefreshRequired: true}
	if ctx == nil || tx == nil || alive == nil || len(edits) == 0 || len(edits) != len(statements) || len(edits) > 500 {
		return out, ErrRequest
	}
	var receipt transactionReceipt
	defer func() {
		data, _ := json.Marshal(receipt)
		out.NativeJSON = string(data)
	}()
	receipt.Begin, err = tx.Call(ctx, "begin_manual_transaction", map[string]any{})
	if err != nil {
		return out, err
	}
	if !acknowledged(receipt.Begin) {
		return out, ErrProtocol
	}
	defer func() {
		if receipt.Commit.Dispatched {
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var rollbackErr error
		receipt.Rollback, rollbackErr = tx.Call(cleanup, "rollback_manual_transaction", map[string]any{})
		if acknowledged(receipt.Rollback) {
			out.Applied, out.Outcomes = 0, nil
		} else {
			out.CommitUncertain = true
			err = errors.Join(contract.ErrDataCommitUncertain, err, rollbackErr)
		}
	}()
	for i, sql := range statements {
		if !alive() {
			return out, contract.ErrRevoked
		}
		r, callErr := tx.Call(ctx, "execute_query", map[string]any{"sql": sql, "maxRows": 1, "timeoutSecs": timeout})
		receipt.Statements = append(receipt.Statements, r)
		if callErr != nil {
			return out, callErr
		}
		q, decodeErr := DecodeQuery(r, nil)
		if decodeErr != nil {
			return out, decodeErr
		}
		if !r.Dispatched || len(q.SQL.Sets) != 1 || q.SQL.Truncated || q.SQL.AffectedRows != 1 {
			return out, contract.ErrDataConflict
		}
		out.Applied++
		out.Outcomes = append(out.Outcomes, contract.DataEditOutcome{Kind: edits[i].Kind, Original: edits[i].Original})
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	if !alive() {
		return out, contract.ErrRevoked
	}
	receipt.Commit, err = tx.Call(ctx, "commit_manual_transaction", map[string]any{})
	if acknowledged(receipt.Commit) {
		out.CommitConfirmed = true
		return out, nil
	}
	if !receipt.Commit.Dispatched {
		return out, errors.Join(ErrProtocol, err)
	}
	out.CommitUncertain = true
	return out, errors.Join(contract.ErrDataCommitUncertain, err)
}

// OriginalGridRow captures a complete scalar row with the ordered primary key.
func OriginalGridRow(t *contract.TableStructure, scope string, row []contract.Cell) *contract.RowSnapshot {
	if scope == "" || len(row) != len(t.Columns) {
		return nil
	}
	snap := &contract.RowSnapshot{Mode: "values", Metadata: scope, Ref: contract.RowRef{Object: t.Object, Database: t.Object.Schema, Table: t.Name}}
	for i, c := range t.Columns {
		v := row[i]
		if v.Truncated || v.Kind != c.ValueKind && (v.Kind != contract.Null || !c.Nullable) {
			return nil
		}
		snap.Columns = append(snap.Columns, c.Name)
		snap.Original = append(snap.Original, v.Clone())
		if c.Key == "PRI" {
			if v.Kind == contract.Null {
				return nil
			}
			snap.Ref.Columns = append(snap.Ref.Columns, c.Name)
			snap.Ref.TypedValues = append(snap.Ref.TypedValues, v.Clone())
			snap.Ref.Values = append(snap.Ref.Values, []byte(v.Text))
		}
	}
	if len(snap.Ref.Columns) == 0 {
		return nil
	}
	return snap
}
