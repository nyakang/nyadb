package milvus

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func writeEvidenceBounded(observations []Receipt) bool {
	bytes := 0
	for _, r := range observations {
		bytes += len(r.Body) + len(r.Request.Body) + 512
		if bytes > 8<<20 {
			return false
		}
	}
	return true
}
func writeAcknowledged(r Receipt, request Request) (int64, error) {
	if !r.Submitted || !r.ResponseComplete || r.WriteOutcomeUnknown {
		return 0, ErrProtocol
	}
	body, e := envelope(r.Body)
	if e != nil {
		return 0, e
	}
	var data map[string]json.RawMessage
	if decode(body["data"], &data) != nil || data == nil {
		return 0, ErrProtocol
	}
	key := "upsertCount"
	if request.Path == "/v2/vectordb/entities/insert" {
		key = "insertCount"
	}
	if request.Path == "/v2/vectordb/entities/delete" {
		key = "deleteCount"
	}
	var count json.Number
	if decode(data[key], &count) != nil {
		return 0, ErrProtocol
	}
	n, e := count.Int64()
	if e != nil || n != 1 {
		return 0, ErrProtocol
	}
	if key != "deleteCount" {
		idKey := "upsertIds"
		if key == "insertCount" {
			idKey = "insertIds"
		}
		var ids []any
		if decode(data[idKey], &ids) != nil || len(ids) != 1 {
			return 0, ErrProtocol
		}
	}
	return n, nil
}
func (l *dataLease) submitEdits(ctx context.Context, id int64, db, name string, supplied contract.DataMutationPlan) (*contract.DataEditResult, error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	p, ok := supplied.(*dataWritePlan)
	if !ok || p == nil || p.owner != l {
		return nil, ErrInvalid
	}
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	l.mu.Lock()
	if e = l.writeAdmission(); e != nil {
		l.mu.Unlock()
		return nil, e
	}
	if l.plan != p || p.closed || p.consumed {
		l.mu.Unlock()
		return nil, ErrInvalid
	}
	p.consumed = true
	snapshot := contract.CloneDataMutationSnapshot(p.snapshot)
	requests := make([]Request, len(p.requests))
	for i, r := range p.requests {
		requests[i] = r.Clone()
	}
	l.mu.Unlock()
	result := &contract.DataEditResult{Sequential: &contract.DataSequentialWriteReceipt{Object: l.object}}
	for i, edit := range snapshot.Edits {
		result.Sequential.Statements = append(result.Sequential.Statements, contract.DataWriteStatementReceipt{EditIndex: i, Kind: edit.Kind, Destination: l.object, State: contract.DataWriteNotSent})
	}
	observations := []Receipt{}
	execute := func() error {
		c, closeClient, e := l.client(ctx)
		if e != nil {
			return e
		}
		defer closeClient()
		for i, request := range requests {
			if e = ctx.Err(); e != nil {
				return e
			}
			collection, before, e := l.original(c, ctx)
			observeWriteRead(&observations, before)
			if e != nil {
				return e
			}
			if !writableCollection(collection) {
				return contract.ErrUnsupported
			}
			edit := snapshot.Edits[i]
			if edit.Original != nil {
				if _, e = l.checkedWriteOriginal(ctx, c, edit.Original, &observations); e != nil {
					return e
				}
			} else {
				var body struct{ Data []map[string]any }
				if decode(request.Body, &body) != nil || len(body.Data) != 1 {
					return ErrProtocol
				}
				if e = l.checkInsertAbsent(ctx, c, collection, body.Data[0], &observations); e != nil {
					return e
				}
			}
			// No claim of native CAS: a different writer may act after this observation.
			_, after, e := l.original(c, ctx)
			observeWriteRead(&observations, after)
			if e != nil {
				return e
			}
			if !writeEvidenceBounded(observations) {
				return ErrBounds
			}
			receipt, e := c.Do(ctx, request)
			statement := &result.Sequential.Statements[i]
			if receipt.Submitted {
				raw, _ := json.Marshal(receipt)
				statement.NativeJSON = string(raw)
				statement.State = contract.DataWriteUnknown
			}
			if e != nil {
				return e
			}
			count, e := writeAcknowledged(receipt, request)
			if e != nil {
				return e
			}
			if edit.Kind != "delete" {
				body, _ := envelope(receipt.Body)
				var data map[string]json.RawMessage
				if decode(body["data"], &data) != nil {
					return ErrProtocol
				}
				idKey := "upsertIds"
				if request.Path == "/v2/vectordb/entities/insert" {
					idKey = "insertIds"
				}
				var ids []any
				if decode(data[idKey], &ids) != nil || len(ids) != 1 {
					return ErrProtocol
				}
				returned, e := dataCell(ids[0])
				if e != nil {
					return ErrProtocol
				}
				for _, f := range collection.Fields {
					if f.PrimaryKey {
						expected := contract.Integer
						if f.Type == "VarChar" {
							expected = contract.Text
						}
						if returned.Kind != expected || returned.Text == "" {
							return ErrProtocol
						}
						if expected == contract.Integer {
							if _, e := json.Number(returned.Text).Int64(); e != nil {
								return ErrProtocol
							}
						}
					}
				}
				if !collectionAutoID(collection) && returned.Text != snapshot.Items[i].EntityID {
					return ErrProtocol
				}
				// Returned generated IDs retain their native numeric/string type in
				// the original statement receipt. Refresh obtains a new row ref;
				// no fabricated saved snapshot or int64-only GeneratedID is used.
			}
			statement.State, statement.AffectedRows = contract.DataWriteAcknowledged, count
			result.Applied++
			result.Outcomes = append(result.Outcomes, contract.DataEditOutcome{Kind: edit.Kind, Original: edit.Original})
			_, post, postErr := l.original(c, ctx)
			observeWriteRead(&observations, post)
			if postErr != nil {
				return postErr
			}
			if !writeEvidenceBounded(observations) {
				return ErrBounds
			}
		}
		return nil
	}
	e = execute()
	result.Incomplete = e != nil || result.Applied != len(snapshot.Edits)
	result.RefreshRequired = result.Applied > 0
	for _, statement := range result.Sequential.Statements {
		result.CommitUncertain = result.CommitUncertain || statement.State == contract.DataWriteUnknown
	}
	if result.CommitUncertain {
		e = errors.Join(contract.ErrDataCommitUncertain, e)
	}
	raw, _ := json.Marshal(struct {
		Object       contract.ObjectRef
		Preview      json.RawMessage
		Observations []Receipt
		Receipt      *contract.DataSequentialWriteReceipt
	}{l.object, json.RawMessage(snapshot.NativeJSON), observations, result.Sequential})
	result.NativeJSON = string(raw)
	l.mu.Lock()
	if result.Incomplete {
		l.writeBlocked = true
	}
	if l.plan == p {
		l.plan = nil
	}
	p.releaseLocked()
	l.mu.Unlock()
	return result, e
}
