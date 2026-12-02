package influxdb

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/nyakang/nyadb/internal/db/contract"
	"slices"
)

func (l *dataLease) submitDelete(ctx context.Context, id int64, db, name string, supplied contract.DataMutationPlan) (*contract.DataEditResult, error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	p, ok := supplied.(*deletePlan)
	if !ok || p == nil || p.owner != l {
		return nil, ErrInvalid
	}
	if !l.pageMu.TryLock() {
		return nil, ErrBusy
	}
	defer l.pageMu.Unlock()
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	l.mu.Lock()
	e = l.deleteAdmissionLocked()
	if e == nil && (p.closed || p.consumed || l.deletePlan != p) {
		e = ErrInvalid
	}
	if e == nil && p.observation != l.observation {
		e = contract.ErrDataConflict
	}
	if e != nil {
		l.mu.Unlock()
		return nil, e
	}
	p.consumed = true
	snapshot := contract.CloneDataMutationSnapshot(p.snapshot)
	targets := slices.Clone(p.targets)
	columns := slices.Clone(p.columns)
	l.mu.Unlock()
	result := &contract.DataEditResult{Sequential: &contract.DataSequentialWriteReceipt{Object: l.object}}
	for i := range targets {
		result.Sequential.Statements = append(result.Sequential.Statements, contract.DataWriteStatementReceipt{EditIndex: i, Kind: "delete", Destination: l.object, State: contract.DataWriteNotSent})
	}
	trace := &deleteTrace{Object: l.object, Scope: deleteScope}
	submitted := false
	c, e := l.s.open(ctx)
	if e == nil {
		defer c.Close()
		for i, target := range targets {
			if e = l.checkDeleteTarget(ctx, c, columns, target, false, trace); e != nil {
				break
			}
			if e = trace.reserve(1); e != nil {
				break
			}
			var native InfluxQLResult
			var receipt Receipt
			native, receipt, e = c.influxQL(ctx, l.object.Catalog, "DELETE FROM "+quoteIdentifier(l.object.Name)+" WHERE "+target.Where, true)
			trace.add(receipt)
			statement := &result.Sequential.Statements[i]
			if !receipt.Submitted {
				if e == nil {
					e = ErrProtocol
				}
				break
			}
			submitted = true
			statement.State = contract.DataWriteUnknown
			raw, _ := json.Marshal(receipt)
			statement.NativeJSON = string(raw)
			if receipt.ResponseComplete && (receipt.Status == 401 || receipt.Status == 403) {
				statement.State = contract.DataWriteFailed
				break
			}
			// HTTP 200 can contain a native statement error. Only this original
			// response can acknowledge the request; later absence cannot replace it.
			if receipt.ResponseComplete && receipt.Status == 200 && len(native.Statements) == 1 && native.Statements[0].ID != nil && *native.Statements[0].ID == 0 && len(native.Statements[0].Series) == 0 {
				if native.Error != "" || native.Statements[0].Error != "" {
					statement.State = contract.DataWriteFailed
					break
				}
				if e == nil {
					statement.State = contract.DataWriteAcknowledged
					statement.AffectedRowsUnknown = true
					// InfluxQL DELETE omits affected-row counts. Keep the
					// acknowledgement separate from the absence observation.
					result.Applied++
					result.Outcomes = append(result.Outcomes, contract.DataEditOutcome{Kind: "delete", Original: snapshot.Edits[i].Original})
					if e = l.checkDeleteTarget(ctx, c, columns, target, true, trace); e != nil {
						break
					}
					continue
				}
			}
			if e == nil {
				e = ErrProtocol
			}
			break
		}
	}
	result.Incomplete = e != nil || result.Applied != len(targets)
	result.RefreshRequired = submitted
	for _, s := range result.Sequential.Statements {
		result.CommitUncertain = result.CommitUncertain || s.State == contract.DataWriteUnknown
	}
	if result.CommitUncertain {
		e = errors.Join(contract.ErrDataCommitUncertain, e)
	}
	if result.Incomplete && e == nil {
		e = contract.ErrDataConflict
	}
	raw, _ := json.Marshal(struct {
		Preview           json.RawMessage
		Execution         *deleteTrace
		Receipt           *contract.DataSequentialWriteReceipt
		PostReadsComplete bool
	}{json.RawMessage(snapshot.NativeJSON), trace, result.Sequential, !result.Incomplete})
	result.NativeJSON = string(raw)
	l.mu.Lock()
	if submitted {
		l.observation++
	}
	if result.Incomplete {
		l.writeBlocked = true
	}
	p.releaseLocked()
	l.mu.Unlock()
	return result, e
}
