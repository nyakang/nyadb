package influxdb

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

const deleteScope = "仅删除原始时间戳与完整标签定位的点；逐条执行，不提供事务或并发锁。提交前检查原始值，提交后回读；未知或未完整核验的结果禁止重放。"

func deletePresentation() *contract.DataMutationPresentation {
	return &contract.DataMutationPresentation{Title: "确认 InfluxDB 点删除", Hint: deleteScope, PreviewLabel: "InfluxDB 原始点删除预览", HistoryLabel: "已确认的 InfluxDB 点删除", DeleteLabel: "删除原始时间戳与完整标签对应的点"}
}

type deleteTarget struct {
	Where  string
	Values []contract.Cell
}
type deletePlan struct {
	owner            *dataLease
	snapshot         contract.DataMutationSnapshot
	targets          []deleteTarget
	columns          []contract.StructureColumn
	observation      uint64
	consumed, closed bool
}

func (p *deletePlan) Snapshot() contract.DataMutationSnapshot {
	p.owner.mu.Lock()
	defer p.owner.mu.Unlock()
	return contract.CloneDataMutationSnapshot(p.snapshot)
}
func (p *deletePlan) releaseLocked() {
	p.closed = true
	p.snapshot = contract.DataMutationSnapshot{}
	p.targets = nil
	p.columns = nil
	if p.owner.deletePlan == p {
		p.owner.deletePlan = nil
	}
}
func (p *deletePlan) Close() error {
	p.owner.mu.Lock()
	defer p.owner.mu.Unlock()
	p.releaseLocked()
	return nil
}

// Roles and native names must be unambiguous; displayed collision aliases
// never become mutation identities. Every tag must be present and nonempty.
func deleteWhere(columns []contract.StructureColumn, row []contract.Cell) (string, error) {
	if len(columns) != len(row) || len(row) < 2 || columns[0].Name != "time" || columns[0].Extra != "influxdb:time" || row[0].Kind != contract.DateTime {
		return "", contract.ErrUnsupported
	}
	stamp, err := time.Parse(time.RFC3339Nano, row[0].Text)
	if err != nil {
		return "", ErrInvalid
	}
	ns := stamp.UnixNano()
	if ns < -9223372036854775806 || ns > 9223372036854775806 || !time.Unix(0, ns).Equal(stamp) {
		return "", ErrInvalid
	}
	parts := []string{"time = " + strconv.FormatInt(ns, 10)}
	seen := map[string]bool{"time": true}
	fields := 0
	for i, c := range columns[1:] {
		v := row[i+1]
		if !validIdentity(c.Name) || seen[c.Name] || c.Comment != c.Name {
			return "", contract.ErrUnsupported
		}
		seen[c.Name] = true
		switch c.Extra {
		case "influxdb:tag":
			if v.Kind != contract.Text || v.Text == "" || v.Truncated || !validQuery(v.Text) {
				return "", contract.ErrUnsupported
			}
			parts = append(parts, quoteIdentifier(c.Name)+" = "+quoteTag(v.Text))
		case "influxdb:field":
			fields++
		default:
			return "", contract.ErrUnsupported
		}
	}
	if fields == 0 {
		return "", contract.ErrUnsupported
	}
	where := strings.Join(parts, " AND ")
	if len(where) > RequestLimit/2 {
		return "", ErrBounds
	}
	return where, nil
}
func quoteTag(s string) string {
	return "'" + strings.NewReplacer("\\", "\\\\", "'", "\\'", "\r", "\\r", "\n", "\\n").Replace(s) + "'"
}
func (l *dataLease) deleteAdmissionLocked() error {
	if l.closed {
		return contract.ErrRevoked
	}
	if l.s.config.Version != 1 || l.s.language != InfluxQL {
		return contract.ErrUnsupported
	}
	if l.writeBlocked {
		return contract.ErrDataCommitUncertain
	}
	if l.pageLost {
		return ErrRetired
	}
	return nil
}
func (l *dataLease) previewDelete(ctx context.Context, id int64, db, name string, edits []contract.DataEdit) (contract.DataMutationPlan, error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	if len(edits) == 0 || len(edits) > contract.DataMaxPageSize {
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
	captured := contract.CloneDataMutationSnapshot(contract.DataMutationSnapshot{Object: l.object, Edits: edits, Presentation: deletePresentation()})
	raw, e := json.Marshal(captured)
	if e != nil || len(raw) > ResponseLimit {
		return nil, ErrBounds
	}
	p := &deletePlan{owner: l, snapshot: captured}
	l.mu.Lock()
	e = l.deleteAdmissionLocked()
	if e == nil && l.deletePlan != nil {
		e = ErrBusy
	}
	if e == nil {
		p.observation = l.observation
		p.columns = slices.Clone(l.columns)
		seen := map[string]bool{}
		for _, edit := range captured.Edits {
			if edit.Kind != "delete" || edit.GraphEndpoints != nil || len(edit.Values) != 0 || edit.Original == nil {
				e = contract.ErrUnsupported
				break
			}
			var index int
			index, e = l.rowIndexLocked(edit.Original.Ref)
			if e != nil {
				break
			}
			if !reflect.DeepEqual(edit.Original, l.snapshotLocked(index, l.object.Catalog, true)) && !reflect.DeepEqual(edit.Original, l.snapshotLocked(index, l.object.Catalog, false)) {
				e = contract.ErrDataConflict
				break
			}
			row := slices.Clone(l.rows[index])
			size := 0
			for _, v := range row {
				size += len(v.Text) + len(v.Bytes)
			}
			if size > contract.DataEditMaxBytes {
				e = contract.ErrDataEditLimit
				break
			}
			var where string
			where, e = deleteWhere(p.columns, row)
			if e != nil {
				break
			}
			if seen[where] {
				e = ErrInvalid
				break
			}
			seen[where] = true
			p.targets = append(p.targets, deleteTarget{Where: where, Values: row})
			p.snapshot.Items = append(p.snapshot.Items, contract.DataMutationItem{Kind: "delete", Destination: l.object, EntityID: where})
		}
	}
	l.mu.Unlock()
	if e != nil {
		return nil, e
	}
	c, e := l.s.open(ctx)
	if e != nil {
		return nil, e
	}
	defer c.Close()
	trace := &deleteTrace{Object: l.object, Scope: deleteScope}
	for _, target := range p.targets {
		if e = l.checkDeleteTarget(ctx, c, p.columns, target, false, trace); e != nil {
			return nil, &DataReadError{NativeJSON: trace.json(), Err: e}
		}
	}
	raw, e = json.Marshal(struct {
		Object       contract.ObjectRef
		Targets      []deleteTarget
		Observations *deleteTrace
	}{l.object, p.targets, trace})
	if e != nil || len(raw) > ResponseLimit {
		return nil, ErrBounds
	}
	p.snapshot.NativeJSON = string(raw)
	l.mu.Lock()
	defer l.mu.Unlock()
	if e = l.deleteAdmissionLocked(); e != nil {
		return nil, e
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	if p.observation != l.observation {
		return nil, contract.ErrDataConflict
	}
	l.deletePlan = p
	return p, nil
}
