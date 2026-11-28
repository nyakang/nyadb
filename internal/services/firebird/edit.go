package firebird

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

type writeReceipt struct {
	Receipt  agentbridge.Receipt
	Original json.RawMessage
}
type transactionReceipt struct {
	Opened                  []writeReceipt
	Statements              []writeReceipt
	Commit, Rollback, Close *writeReceipt
}

func originalReceipt(r agentbridge.Receipt) writeReceipt {
	return writeReceipt{Receipt: r.Clone(), Original: append(json.RawMessage(nil), r.OriginalResponse()...)}
}
func controlAcknowledged(r agentbridge.Receipt) bool {
	var value struct {
		OK bool `json:"ok"`
	}
	return r.Dispatched && r.ExecutorAcknowledged && r.RemoteError == nil && json.Unmarshal(r.Result, &value) == nil && value.OK
}
func (s *Session) DataEdits() contract.DataEdits {
	if s.config.Charset != "UTF8" || s.config.DataCharset != "" || s.config.SQLDialect != 3 {
		return contract.DataEdits{}
	}
	return contract.DataEdits{NativeReceipts: true, Saver: s.save, Verify: s.verifyDataWrite}
}
func (s *Session) save(ctx context.Context, id int64, database, name string, edits []contract.DataEdit) (out *contract.DataEditResult, err error) {
	out = &contract.DataEditResult{RefreshRequired: true}
	if ctx == nil || id != s.profileID || database != s.config.Database || len(edits) == 0 || len(edits) > 500 {
		return out, connections.ErrInvalid
	}
	if s.config.Charset != "UTF8" || s.config.DataCharset != "" || s.config.SQLDialect != 3 {
		return out, contract.ErrUnsupported
	}
	edits = contract.CloneDataMutationSnapshot(contract.DataMutationSnapshot{Edits: edits}).Edits
	var native transactionReceipt
	original, opened, err := s.process.openSnapshot(ctx, false, false, true)
	for _, r := range opened {
		native.Opened = append(native.Opened, originalReceipt(r))
		s.observed("write-open", r)
	}
	defer func() { raw, _ := json.Marshal(native); out.NativeJSON = string(raw) }()
	if err != nil {
		return out, err
	}
	commitAttempted, writeDispatched := false, false
	defer func() {
		if !out.CommitConfirmed && !commitAttempted {
			rollbackCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			r, e := original.Call(rollbackCtx, "rollback_manual_transaction", map[string]any{})
			cancel()
			receipt := originalReceipt(r)
			native.Rollback = &receipt
			s.observed("write-rollback", r)
			if controlAcknowledged(r) {
				out.Applied = 0
				out.Outcomes = nil
			} else if writeDispatched {
				out.CommitUncertain = true
				err = errors.Join(contract.ErrDataCommitUncertain, err, e)
			} else {
				err = errors.Join(err, e)
			}
		}
		r, e := original.Close()
		receipt := originalReceipt(r)
		native.Close = &receipt
		s.observed("write-close", r)
		// A successful original COMMIT remains authoritative if later cleanup fails.
		if !out.CommitConfirmed {
			err = errors.Join(err, e)
		}
	}()
	t, err := s.resolveData(ctx, original, id, database, name, contract.ObjectRef{})
	if err != nil {
		return out, err
	}
	if !t.Editable {
		return out, contract.ErrDataReadOnly
	}
	var statements []string
	budget := 0
	for _, edit := range edits {
		sql, e := s.editStatement(t, edit)
		if e != nil {
			return out, e
		}
		budget += len(sql)
		if budget > 8<<20 {
			return out, contract.ErrDataEditLimit
		}
		statements = append(statements, sql)
	}
	for i, sql := range statements {
		r, e := original.Call(ctx, "execute_query", map[string]any{"sql": sql, "maxRows": 1, "timeoutSecs": s.config.QueryTimeoutSeconds})
		native.Statements = append(native.Statements, originalReceipt(r))
		writeDispatched = writeDispatched || r.Dispatched
		s.observed("write-statement", r)
		if e != nil {
			if r.RemoteError != nil && r.RemoteError.SQLState == "40001" {
				return out, errors.Join(contract.ErrDataConflict, e)
			}
			return out, e
		}
		q, e := agentbridge.DecodeQuery(r, DecodeValue)
		if e != nil {
			return out, e
		}
		if q.SQL.Truncated || q.SQL.AffectedRows != 1 {
			return out, contract.ErrDataConflict
		}
		out.Applied++
		out.Outcomes = append(out.Outcomes, contract.DataEditOutcome{Kind: edits[i].Kind, Original: edits[i].Original})
	}
	if e := ctx.Err(); e != nil {
		return out, e
	}
	commitAttempted = true
	r, e := original.Call(ctx, "commit_manual_transaction", map[string]any{})
	receipt := originalReceipt(r)
	native.Commit = &receipt
	s.observed("write-commit", r)
	if !controlAcknowledged(r) {
		out.CommitUncertain = true
		return out, errors.Join(contract.ErrDataCommitUncertain, e)
	}
	out.CommitConfirmed = true
	return out, nil
}
func (s *Session) verifyDataWrite(ctx context.Context, id int64, database, name string, result *contract.DataEditResult) (*contract.DataVerification, error) {
	if result == nil {
		return nil, connections.ErrInvalid
	}
	if _, e := s.dataMetadata(ctx, id, database, name); e != nil {
		return nil, e
	}
	// Later row equality cannot establish original trigger/transaction outcome.
	return &contract.DataVerification{Status: "indeterminate"}, nil
}

var _ contract.DataEditsProvider = (*Session)(nil)
