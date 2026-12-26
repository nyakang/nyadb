package dynamodb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// dataWritePlan binds one immutable native write batch to the data lease and
// the exact complete base-table observation that authorized it. A plan is
// consumed once and cannot be reconstructed from a later read.
type dataWritePlan struct {
	owner            *dataLease
	snapshot         contract.DataMutationSnapshot
	requests         []Request
	closed, consumed bool
}

func (p *dataWritePlan) Snapshot() contract.DataMutationSnapshot {
	if p == nil || p.owner == nil {
		return contract.DataMutationSnapshot{}
	}
	p.owner.mu.Lock()
	defer p.owner.mu.Unlock()
	return contract.CloneDataMutationSnapshot(p.snapshot)
}
func (p *dataWritePlan) Close() error {
	if p == nil || p.owner == nil {
		return nil
	}
	p.owner.mu.Lock()
	defer p.owner.mu.Unlock()
	p.releaseLocked()
	return nil
}
func (p *dataWritePlan) releaseLocked() {
	p.closed = true
	p.snapshot = contract.DataMutationSnapshot{}
	p.requests = nil
	if p.owner.plan == p && !p.consumed {
		p.owner.plan = nil
	}
}

func dynamodbWritePresentation() *contract.DataMutationPresentation {
	return &contract.DataMutationPresentation{
		Title:        "确认 DynamoDB 条目更改",
		Hint:         "每条原生请求独立确认。新增使用条件写入，替换和删除保留原始条目回执，主键变化使用原子迁移。结果不确定时会保留草稿并禁止重放。",
		PreviewLabel: "DynamoDB 原生写入完整预览", HistoryLabel: "已确认的 DynamoDB 条目更改",
		CreateLabel: "新增 DynamoDB 条目", UpdateLabel: "替换 DynamoDB 条目", DeleteLabel: "删除 DynamoDB 条目",
		ReplaceLabel: "替换 DynamoDB 条目",
	}
}
func dynamodbReceiptPresentation() *contract.NativeWriteReceiptPresentation {
	return &contract.NativeWriteReceiptPresentation{
		Title: "DynamoDB 原生写入回执", JSONLabel: "DynamoDB 原生写入回执 JSON",
		Hint:           "每条请求只保留原始响应。未知结果不会自动重放，后续读取不能替代原始写入确认。",
		ExportFilename: "dynamodb-write-receipt.json",
	}
}

func (l *dataLease) writeAdmission() error {
	if l.closed {
		return contract.ErrRevoked
	}
	if l.writeBlocked {
		return contract.ErrDataCommitUncertain
	}
	if l.retired {
		return ErrRetired
	}
	return nil
}

func cloneDataValueJSON(v contract.DataValue) ([]byte, error) {
	if v.Default || v.Null || v.Binary || v.Kind != contract.JSON || len(v.Bytes) != 0 || v.Text == "" {
		return nil, ErrInvalid
	}
	if len(v.Text) > DocumentLimit || !json.Valid([]byte(v.Text)) {
		return nil, ErrInvalid
	}
	return bytes.Clone([]byte(v.Text)), nil
}
func dataEditValue(edit contract.DataEdit, name string) (contract.DataValue, bool) {
	v, ok := edit.Values[name]
	return v, ok
}

// mergeDynamoDocument overlays a changed key JSON value on a complete document.
// The document editor owns the complete item, while the key editor owns only
// the table key attributes. User attributes with the same names are preserved
// from the key editor's value.
func mergeDynamoDocument(document, key []byte) ([]byte, error) {
	var doc, keys map[string]json.RawMessage
	if decodeNativeJSON(document, &doc, DocumentLimit) != nil || doc == nil || decodeNativeJSON(key, &keys, DocumentLimit) != nil || keys == nil {
		return nil, ErrInvalid
	}
	for name, value := range keys {
		doc[name] = bytes.Clone(value)
	}
	return json.Marshal(doc)
}

// validateDocumentKey accepts only the table's key attributes in the key
// editor.  The complete document editor remains responsible for all other
// user attributes, including attributes whose names happen to resemble keys.
func validateDocumentKey(table Table, raw []byte) error {
	var object map[string]json.RawMessage
	if decodeNativeJSON(raw, &object, DocumentLimit) != nil || object == nil {
		return ErrInvalid
	}
	want := map[string]bool{table.PartitionKey.Name: true}
	if table.SortKey != nil {
		want[table.SortKey.Name] = true
	}
	if len(object) != len(want) {
		return ErrInvalid
	}
	for name := range object {
		if !want[name] {
			return ErrInvalid
		}
	}
	native, err := DocumentItem(raw)
	if err != nil {
		return err
	}
	_, err = ItemKey(table, native)
	return err
}

func itemFromEdit(table Table, edit contract.DataEdit, currentDoc, currentKey []byte) (oldKey, item []byte, err error) {
	keyValue, hasKey := dataEditValue(edit, "key")
	documentValue, hasDocument := dataEditValue(edit, "document")
	if edit.Kind == "delete" {
		if len(edit.Values) != 0 {
			return nil, nil, ErrInvalid
		}
		if len(currentKey) == 0 {
			return nil, nil, ErrInvalid
		}
		plainKey, e := ItemDocument(currentKey)
		if e != nil {
			return nil, nil, e
		}
		return plainKey, nil, nil
	}
	if hasDocument {
		if documentValue.Default || documentValue.Null || documentValue.Binary || documentValue.Kind != contract.JSON {
			return nil, nil, ErrInvalid
		}
		item = bytes.Clone([]byte(documentValue.Text))
		if _, err = DocumentItem(item); err != nil {
			return nil, nil, err
		}
	} else if len(currentDoc) > 0 {
		item = bytes.Clone(currentDoc)
		if _, err = DocumentItem(item); err != nil {
			return nil, nil, err
		}
	} else {
		return nil, nil, ErrInvalid
	}
	if hasKey {
		keyJSON, e := cloneDataValueJSON(keyValue)
		if e != nil {
			return nil, nil, e
		}
		if e = validateDocumentKey(table, keyJSON); e != nil {
			return nil, nil, e
		}
		documentJSON, e := mergeDynamoDocument(item, keyJSON)
		if e != nil {
			return nil, nil, e
		}
		if _, e = DocumentItem(documentJSON); e != nil {
			return nil, nil, e
		}
		item = documentJSON
	}
	nativeItem, err := DocumentItem(item)
	if err != nil {
		return nil, nil, err
	}
	newKey, err := ItemKey(table, nativeItem)
	if err != nil {
		return nil, nil, err
	}
	plainNewKey, err := ItemDocument(newKey)
	if err != nil {
		return nil, nil, err
	}
	if edit.Kind == "insert" {
		return plainNewKey, item, nil
	}
	if len(currentKey) == 0 {
		return nil, nil, ErrInvalid
	}
	plainOldKey, err := ItemDocument(currentKey)
	if err != nil {
		return nil, nil, err
	}
	return plainOldKey, item, nil
}

func writeReceiptJSON(object contract.ObjectRef, preview json.RawMessage, observations, writes []Receipt) string {
	raw, _ := json.Marshal(struct {
		Object       contract.ObjectRef
		Preview      json.RawMessage
		Observations []Receipt
		Writes       []Receipt
	}{object, preview, observations, writes})
	return string(raw)
}

func (l *dataLease) previewEdits(ctx context.Context, id int64, db, name string, edits []contract.DataEdit) (contract.DataMutationPlan, error) {
	if ctx == nil || len(edits) == 0 || len(edits) > contract.DataMaxPageSize {
		return nil, ErrBounds
	}
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	// A projected secondary-index page does not contain complete items and is
	// explicitly read-only. Require a complete base-table or ALL projection
	// observation before any native write plan can be created.
	l.pageMu.Lock()
	complete := l.reader != nil && l.reader.completeItems
	l.pageMu.Unlock()
	if !complete {
		return nil, contract.ErrUnsupported
	}
	captured := contract.CloneDataMutationSnapshot(contract.DataMutationSnapshot{Object: l.object, Edits: edits, Presentation: dynamodbWritePresentation()})
	l.mu.Lock()
	if e := l.writeAdmission(); e != nil {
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
	child, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	c, e := l.s.open(child)
	if e != nil {
		return nil, e
	}
	defer c.Close()
	observations := []Receipt{}
	table, e := l.original(child, c, &observations)
	if e != nil {
		return nil, e
	}
	requests := make([]Request, 0, len(edits))
	items := make([]contract.DataMutationItem, 0, len(edits))
	seen := map[string]bool{}
	for _, edit := range captured.Edits {
		if edit.GraphEndpoints != nil {
			return nil, contract.ErrUnsupported
		}
		if edit.Kind != "insert" && edit.Kind != "update" && edit.Kind != "delete" && edit.Kind != "replace" {
			return nil, contract.ErrUnsupported
		}
		var currentDoc, currentKey []byte
		if edit.Kind != "insert" {
			if edit.Original == nil {
				return nil, ErrInvalid
			}
			identity, e := l.decodeRef(edit.Original.Ref)
			if e != nil || !identity.Complete {
				return nil, contract.ErrUnsupported
			}
			record, e := l.readRow(child, c, identity, &observations)
			if e != nil {
				return nil, e
			}
			currentDoc, currentKey = record.Document, record.Key
		}
		oldKey, item, e := itemFromEdit(table, edit, currentDoc, currentKey)
		if e != nil {
			return nil, fmt.Errorf("DynamoDB write item: %w", e)
		}
		operation := "put"
		if edit.Kind == "insert" {
			operation = "insert"
		} else if edit.Kind == "delete" {
			operation = "delete"
		}
		statement := Statement{Operation: operation, Table: table.Name, Key: oldKey, Item: item}
		request, e := CompileWrite(table, statement)
		if e != nil {
			return nil, fmt.Errorf("DynamoDB compile write: %w", e)
		}
		if edit.Kind == "insert" {
			// Make the absence observation explicit. CompileWrite still supplies
			// the native conditional expression for the actual one-attempt write.
			nativeKey, keyErr := DocumentItem(oldKey)
			if keyErr != nil {
				return nil, keyErr
			}
			var body map[string]json.RawMessage
			if decodeNativeJSON(nativeKey, &body, DocumentLimit) != nil {
				return nil, ErrInvalid
			}
			probe, e := c.native(child, "GetItem", map[string]any{"TableName": table.Name, "Key": body, "ConsistentRead": true})
			observations = append(observations, probe.Clone())
			if e != nil {
				return nil, e
			}
			var reply struct{ Item json.RawMessage }
			if decodeNativeJSON(probe.Body, &reply, ResponseLimit) != nil {
				return nil, ErrProtocol
			}
			if len(reply.Item) > 0 && string(reply.Item) != "null" {
				return nil, contract.ErrDataConflict
			}
		}
		nativeKey, e := DocumentItem(oldKey)
		if e != nil {
			return nil, e
		}
		canonical, e := canonicalKey(nativeKey)
		if e != nil {
			return nil, e
		}
		keyIdentity := string(canonical)
		if seen[keyIdentity] {
			return nil, ErrInvalid
		}
		seen[keyIdentity] = true
		requests = append(requests, request)
		items = append(items, contract.DataMutationItem{Kind: edit.Kind, EntityID: string(oldKey), Destination: l.object})
	}
	preview, _ := json.Marshal(struct {
		Object   contract.ObjectRef
		Requests []Request
		Reads    []Receipt
	}{l.object, requests, observations})
	if len(preview) > RequestLimit {
		return nil, ErrBounds
	}
	captured.Items = items
	captured.NativeJSON = string(preview)
	plan := &dataWritePlan{owner: l, snapshot: captured, requests: requests}
	l.mu.Lock()
	defer l.mu.Unlock()
	if e = l.writeAdmission(); e != nil {
		return nil, e
	}
	if e = child.Err(); e != nil {
		return nil, e
	}
	l.plan = plan
	return plan, nil
}

func writeAcknowledged(receipt Receipt, request Request) (int64, error) {
	if !receipt.Submitted || !receipt.ResponseComplete || receipt.WriteOutcomeUnknown {
		return 0, ErrProtocol
	}
	if request.Operation != "DeleteItem" {
		return 1, nil
	}
	var body map[string]json.RawMessage
	if decodeNativeJSON(receipt.Body, &body, ResponseLimit) != nil {
		return 0, ErrProtocol
	}
	if raw := body["Attributes"]; len(raw) == 0 || string(raw) == "null" || string(raw) == "{}" {
		return 0, nil
	}
	return 1, nil
}

func (l *dataLease) submitEdits(ctx context.Context, id int64, db, name string, supplied contract.DataMutationPlan) (*contract.DataEditResult, error) {
	if e := l.identity(id, db, name); e != nil {
		return nil, e
	}
	plan, ok := supplied.(*dataWritePlan)
	if !ok || plan == nil || plan.owner != l {
		return nil, ErrInvalid
	}
	child, done, e := l.begin(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	l.mu.Lock()
	if e = l.writeAdmission(); e != nil || l.plan != plan || plan.closed || plan.consumed {
		l.mu.Unlock()
		if e == nil {
			e = ErrInvalid
		}
		return nil, e
	}
	plan.consumed = true
	snapshot := contract.CloneDataMutationSnapshot(plan.snapshot)
	requests := make([]Request, len(plan.requests))
	for i := range plan.requests {
		requests[i] = plan.requests[i].Clone()
	}
	l.mu.Unlock()
	result := &contract.DataEditResult{Sequential: &contract.DataSequentialWriteReceipt{Object: l.object}}
	for i, edit := range snapshot.Edits {
		result.Sequential.Statements = append(result.Sequential.Statements, contract.DataWriteStatementReceipt{EditIndex: i, Kind: edit.Kind, Destination: l.object, State: contract.DataWriteNotSent})
	}
	observations := []Receipt{}
	writes := []Receipt{}
	var runErr error
	for i, request := range requests {
		if e = child.Err(); e != nil {
			runErr = e
			break
		}
		if edit := snapshot.Edits[i]; edit.Original != nil {
			identity, readErr := l.decodeRef(edit.Original.Ref)
			if readErr == nil && !identity.Complete {
				readErr = contract.ErrUnsupported
			}
			if readErr == nil {
				c, openErr := l.s.open(child)
				if openErr != nil {
					readErr = openErr
				} else {
					_, readErr = l.readRow(child, c, identity, &observations)
					c.Close()
				}
			}
			if readErr != nil {
				statement := &result.Sequential.Statements[i]
				statement.State = contract.DataWriteFailed
				reason, _ := json.Marshal(map[string]string{"error": readErr.Error()})
				statement.NativeJSON = string(reason)
				runErr = readErr
				break
			}
		}
		receipt, callErr := cDoWithOpen(child, l, request)
		writes = append(writes, receipt.Clone())
		statement := &result.Sequential.Statements[i]
		if receipt.WriteOutcomeUnknown {
			statement.State = contract.DataWriteUnknown
			raw, _ := json.Marshal(receipt)
			statement.NativeJSON = string(raw)
			result.CommitUncertain = true
			runErr = callErr
			break
		}
		if callErr != nil {
			statement.State = contract.DataWriteFailed
			raw, _ := json.Marshal(receipt)
			statement.NativeJSON = string(raw)
			runErr = callErr
			break
		}
		count, ackErr := writeAcknowledged(receipt, request)
		if ackErr != nil {
			statement.State = contract.DataWriteUnknown
			raw, _ := json.Marshal(receipt)
			statement.NativeJSON = string(raw)
			result.CommitUncertain = true
			runErr = ackErr
			break
		}
		statement.State, statement.AffectedRows = contract.DataWriteAcknowledged, count
		receiptJSON, _ := json.Marshal(receipt)
		statement.NativeJSON = string(receiptJSON)
		result.Applied++
		result.Outcomes = append(result.Outcomes, contract.DataEditOutcome{Kind: snapshot.Edits[i].Kind, Original: snapshot.Edits[i].Original})
	}
	result.Incomplete = result.Applied != len(snapshot.Edits)
	result.RefreshRequired = result.Applied > 0
	if result.CommitUncertain {
		runErr = errors.Join(contract.ErrDataCommitUncertain, runErr)
	}
	result.NativeJSON = writeReceiptJSON(l.object, []byte(snapshot.NativeJSON), observations, writes)
	l.mu.Lock()
	if result.CommitUncertain {
		l.writeBlocked = true
	}
	if l.plan == plan {
		l.plan = nil
	}
	plan.releaseLocked()
	l.mu.Unlock()
	return result, runErr
}

func cDoWithOpen(ctx context.Context, l *dataLease, request Request) (Receipt, error) {
	c, e := l.s.open(ctx)
	if e != nil {
		return Receipt{}, e
	}
	defer c.Close()
	return c.Do(ctx, request)
}

var _ contract.DataMutationPlan = (*dataWritePlan)(nil)
