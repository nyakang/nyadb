package milvus

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type dataWritePlan struct {
	owner            *dataLease
	snapshot         contract.DataMutationSnapshot
	requests         []Request
	closed, consumed bool
}

func (p *dataWritePlan) Snapshot() contract.DataMutationSnapshot {
	p.owner.mu.Lock()
	defer p.owner.mu.Unlock()
	return contract.CloneDataMutationSnapshot(p.snapshot)
}
func (p *dataWritePlan) releaseLocked() {
	p.closed = true
	p.snapshot = contract.DataMutationSnapshot{}
	p.requests = nil
	if p.owner.plan == p && !p.consumed {
		p.owner.plan = nil
	}
}
func (p *dataWritePlan) Close() error {
	p.owner.mu.Lock()
	defer p.owner.mu.Unlock()
	p.releaseLocked()
	return nil
}
func observeWriteRead(out *[]Receipt, r Receipt) {
	if out != nil {
		*out = append(*out, r.Clone())
	}
}
func (l *dataLease) writeAdmission() error {
	if l.closed {
		return contract.ErrRevoked
	}
	if l.writeBlocked {
		return contract.ErrDataCommitUncertain
	}
	if l.pageLost {
		return ErrRetired
	}
	return nil
}
func (l *dataLease) checkedWriteOriginal(ctx context.Context, c *Client, original *contract.RowSnapshot, observations *[]Receipt) (dataRecord, error) {
	if original == nil {
		return dataRecord{}, ErrInvalid
	}
	identity, e := l.decodeRef(original.Ref)
	if e != nil {
		return dataRecord{}, e
	}
	record, e := l.observeOriginalRecord(ctx, c, identity, observations)
	if e != nil {
		return record, e
	}
	expected, e := l.snapshot(record, identity.Names)
	if e != nil {
		return record, e
	}
	if !slices.Equal(original.Columns, identity.Names) || original.Metadata != identity.Schema || !reflect.DeepEqual(original.Fingerprints, expected.Fingerprints) {
		return record, contract.ErrDataConflict
	}
	switch original.Mode {
	case "fingerprints":
		if len(original.Original) != 0 {
			return record, contract.ErrDataConflict
		}
	case "values":
		if !reflect.DeepEqual(original.Original, record.values) {
			return record, contract.ErrDataConflict
		}
	default:
		return record, contract.ErrDataConflict
	}
	return record, nil
}
func (l *dataLease) checkInsertAbsent(ctx context.Context, c *Client, collection Collection, entity map[string]any, observations *[]Receipt) error {
	if collectionAutoID(collection) {
		return nil
	}
	key := ""
	for _, f := range collection.Fields {
		if f.PrimaryKey {
			key = f.Name
		}
	}
	id, ok := entity[key]
	if !ok || key == "" {
		return ErrInvalid
	}
	literal, e := json.Marshal(id)
	if e != nil {
		return ErrInvalid
	}
	r, e := c.native(ctx, "entities/query", map[string]any{"dbName": l.object.Catalog, "collectionName": l.object.Name, "filter": key + " == " + string(literal), "outputFields": []string{key}, "limit": 2, "consistencyLevel": "Strong"})
	observeWriteRead(observations, r)
	if e != nil {
		return e
	}
	body, e := envelope(r.Body)
	if e != nil {
		return e
	}
	var rows []map[string]any
	if decode(body["data"], &rows) != nil || rows == nil {
		return ErrProtocol
	}
	if len(rows) != 0 {
		return contract.ErrDataConflict
	}
	return nil
}
func (l *dataLease) previewEdits(ctx context.Context, id int64, db, name string, edits []contract.DataEdit) (contract.DataMutationPlan, error) {
	if ctx == nil || len(edits) == 0 || len(edits) > contract.DataMaxPageSize {
		return nil, ErrBounds
	}
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	captured := contract.CloneDataMutationSnapshot(contract.DataMutationSnapshot{Object: l.object, Edits: edits, Presentation: writePresentation()})
	raw, e := json.Marshal(captured)
	if e != nil || len(raw) > RequestLimit {
		return nil, ErrBounds
	}
	l.mu.Lock()
	if e = l.writeAdmission(); e != nil {
		l.mu.Unlock()
		return nil, e
	}
	if l.planning || l.plan != nil {
		l.mu.Unlock()
		return nil, ErrBusy
	}
	l.planning = true
	l.mu.Unlock()
	defer func() { l.mu.Lock(); l.planning = false; l.mu.Unlock() }()
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	c, closeClient, e := l.client(ctx)
	if e != nil {
		return nil, e
	}
	defer closeClient()
	collection, before, e := l.original(c, ctx)
	if e != nil {
		return nil, e
	}
	if !writableCollection(collection) {
		return nil, contract.ErrUnsupported
	}
	if collectionAutoID(collection) {
		captured.Presentation = autoIDWritePresentation()
	}
	observations := []Receipt{before.Clone()}
	requests := make([]Request, 0, len(edits))
	seen := map[string]bool{}
	for _, edit := range captured.Edits {
		if edit.GraphEndpoints != nil {
			return nil, contract.ErrUnsupported
		}
		body := map[string]any{"dbName": l.object.Catalog, "collectionName": l.object.Name}
		operation := "entities/upsert"
		entityID := ""
		switch edit.Kind {
		case "insert", "update", "delete":
		default:
			return nil, contract.ErrUnsupported
		}
		var original json.RawMessage
		if edit.Kind == "insert" {
			if edit.Original != nil {
				return nil, ErrInvalid
			}
		} else {
			record, e := l.checkedWriteOriginal(ctx, c, edit.Original, &observations)
			if e != nil {
				return nil, e
			}
			original = record.raw
			entityID = record.id.Text
		}
		if edit.Kind == "delete" {
			if len(edit.Values) != 0 {
				return nil, ErrInvalid
			}
			operation = "entities/delete"
			var row map[string]any
			if decode(original, &row) != nil {
				return nil, ErrProtocol
			}
			for _, f := range collection.Fields {
				if f.PrimaryKey {
					literal, _ := json.Marshal(row[f.Name])
					body["filter"] = f.Name + " == " + string(literal)
				}
			}
		} else {
			entity, e := completeWriteEntity(collection, original, edit)
			if e != nil {
				return nil, e
			}
			if edit.Kind == "insert" {
				if e = l.checkInsertAbsent(ctx, c, collection, entity, &observations); e != nil {
					return nil, e
				}
			}
			for _, f := range collection.Fields {
				if f.PrimaryKey {
					value, e := dataCell(entity[f.Name])
					if e != nil {
						return nil, e
					}
					entityID = value.Text
				}
			}
			if edit.Kind == "insert" && collectionAutoID(collection) {
				operation = "entities/insert"
				entityID = ""
			}
			body["data"] = []any{entity}
		}
		if operation != "entities/insert" {
			if entityID == "" || seen[entityID] {
				return nil, ErrInvalid
			}
			seen[entityID] = true
		}
		raw, e := json.Marshal(body)
		if e != nil || len(raw) > contract.DataEditMaxBytes {
			return nil, ErrBounds
		}
		requests = append(requests, Request{Method: "POST", Path: "/v2/vectordb/" + operation, Body: raw})
		captured.Items = append(captured.Items, contract.DataMutationItem{Kind: edit.Kind, EntityID: entityID, Destination: l.object})
		if !writeEvidenceBounded(observations) {
			return nil, ErrBounds
		}
	}
	_, after, e := l.original(c, ctx)
	observeWriteRead(&observations, after)
	if e != nil {
		return nil, e
	}
	parameters := make([]json.RawMessage, len(requests))
	for i, request := range requests {
		parameters[i] = append(json.RawMessage(nil), request.Body...)
	}
	raw, e = json.Marshal(struct {
		Object       contract.ObjectRef
		Parameters   []json.RawMessage
		Observations []Receipt
		Requests     []Request
	}{l.object, parameters, observations, requests})
	if e != nil || len(raw) > 32<<20 {
		return nil, ErrBounds
	}
	captured.NativeJSON = string(raw)
	p := &dataWritePlan{owner: l, snapshot: captured, requests: requests}
	l.mu.Lock()
	defer l.mu.Unlock()
	if e = l.writeAdmission(); e != nil {
		return nil, e
	}
	if e = ctx.Err(); e != nil {
		return nil, e
	}
	l.plan = p
	return p, nil
}
