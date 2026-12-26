package dynamodb

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func writeFixture(t *testing.T) nativeFixture {
	t.Helper()
	if os.Getenv("NYADB_DYNAMODB_WRITE_IT") != "1" {
		t.Skip("owned DynamoDB write fixture required")
	}
	return fixture(t)
}

func write184Item(pk string, sk int, payload string) map[string]any {
	return map[string]any{"pk": map[string]string{"S": pk}, "sk": map[string]string{"N": fmt.Sprint(sk)}, "_id": map[string]string{"S": "user id " + fmt.Sprint(sk)}, "payload": map[string]string{"S": payload}, "amount": map[string]string{"N": "12345678901234567890.123456789012345678"}}
}
func write184Document(t *testing.T, row *contract.DataRow, payload string) string {
	t.Helper()
	var doc map[string]any
	if e := json.Unmarshal([]byte(row.Values["document"].Text), &doc); e != nil {
		t.Fatal(e)
	}
	doc["payload"] = payload
	raw, e := json.Marshal(doc)
	if e != nil {
		t.Fatal(e)
	}
	return string(raw)
}
func write184Page(t *testing.T, l *dataLease, filter string) *contract.DataPage {
	t.Helper()
	p, e := l.page(t.Context(), l.object.ProfileID, l.object.Catalog, l.object.Name, contract.DataOptions{Object: l.object, Limit: 20, FilterColumn: "_dynamodb_request", FilterMode: "dynamodb_native", FilterValue: filter})
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func write184Row(t *testing.T, l *dataLease, p *contract.DataPage, sk string) (*contract.RowSnapshot, *contract.DataRow) {
	t.Helper()
	for i, row := range p.Rows {
		if strings.Contains(row[0].Text, fmt.Sprintf(`"sk":%s`, sk)) {
			full, e := l.row(t.Context(), l.object.ProfileID, l.object.Catalog, l.object.Name, *p.RowRefs[i])
			if e != nil {
				t.Fatal(e)
			}
			return full.Snapshot, full
		}
	}
	t.Fatalf("row sk %s not found", sk)
	return nil, nil
}
func write184Edit(kind string, original *contract.RowSnapshot, values map[string]contract.DataValue) contract.DataEdit {
	return contract.DataEdit{Kind: kind, Original: original, Values: values}
}
func write184Apply(t *testing.T, l *dataLease, edit contract.DataEdit) *contract.DataEditResult {
	t.Helper()
	r := l.Runtime()
	plan, e := r.PreviewEdits(t.Context(), l.object.ProfileID, l.object.Catalog, l.object.Name, []contract.DataEdit{edit})
	if e != nil {
		t.Fatalf("preview %v mode=%q columns=%v originals=%d refcols=%v values=%v", e, edit.Original.Mode, edit.Original.Columns, len(edit.Original.Original), edit.Original.Ref.Columns, edit.Values)
	}
	result, e := r.SubmitEdits(t.Context(), l.object.ProfileID, l.object.Catalog, l.object.Name, plan)
	_ = plan.Close()
	if e != nil || !contract.DataWriteComplete(result, 1) {
		t.Fatal("submit", e, result)
	}
	return result
}

func TestDynamoDBNativeGridWritesKeepImmutableReceiptsAndTypedKeys(t *testing.T) {
	f := writeFixture(t)
	c, e := Open(t.Context(), config(f), f.Secret, f.Token)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	admin := func(operation string, body any) {
		// The product client intentionally rejects schema administration. The
		// fixture helper performs this disposable setup through the signed native
		// endpoint, matching the existing metadata/data integration tests.
		fixtureAdmin(t, f, operation, body)
	}
	admin("CreateTable", map[string]any{"TableName": "write184", "AttributeDefinitions": []any{map[string]string{"AttributeName": "pk", "AttributeType": "S"}, map[string]string{"AttributeName": "sk", "AttributeType": "N"}}, "KeySchema": []any{map[string]string{"AttributeName": "pk", "KeyType": "HASH"}, map[string]string{"AttributeName": "sk", "KeyType": "RANGE"}}, "BillingMode": "PAY_PER_REQUEST"})
	for sk := 1; sk <= 4; sk++ {
		nativeDo(t, c, "PutItem", map[string]any{"TableName": "write184", "Item": write184Item("write184", sk, "original"), "ConditionExpression": "attribute_not_exists(pk)"})
	}
	s := session179(t, 184, config(f), f.Secret, f.Token)
	lease, e := s.ReserveDataDocument(s.Namespace("").Object("table", "write184"))
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Close()
	l := lease.(*dataLease)
	if !l.Runtime().Capabilities.EditableTables || l.Runtime().PreviewEdits == nil || l.Runtime().SubmitEdits == nil {
		t.Fatal("DynamoDB complete table did not advertise immutable writes")
	}
	page := write184Page(t, l, `{"filter":{"pk":"write184"}}`)
	original, full := write184Row(t, l, page, "1")
	updated := write184Document(t, full, "updated same key")
	result := write184Apply(t, l, write184Edit("update", original, map[string]contract.DataValue{"document": {Kind: contract.JSON, Text: updated}}))
	if result.RefreshRequired != true || result.Sequential == nil || result.Sequential.Statements[0].State != contract.DataWriteAcknowledged || result.Outcomes[0].Saved != nil {
		t.Fatal("write receipt semantics", result)
	}
	read := nativeDo(t, c, "GetItem", map[string]any{"TableName": "write184", "Key": map[string]any{"pk": map[string]string{"S": "write184"}, "sk": map[string]string{"N": "1"}}, "ConsistentRead": true})
	if !strings.Contains(string(read.Body), "updated same key") || !strings.Contains(string(result.NativeJSON), "PutItem") {
		t.Fatal("same-key replacement or receipt", string(read.Body))
	}
	insertDoc := `{"pk":"write184","sk":5,"_id":"inserted user id","payload":"inserted","amount":{"$dbxDynamoDb":{"type":"number","value":"12345678901234567890.123456789012345678"}}}`
	write184Apply(t, l, write184Edit("insert", nil, map[string]contract.DataValue{"document": {Kind: contract.JSON, Text: insertDoc}}))
	duplicate := write184Edit("insert", nil, map[string]contract.DataValue{"document": {Kind: contract.JSON, Text: insertDoc}})
	if _, e := l.Runtime().PreviewEdits(t.Context(), l.object.ProfileID, l.object.Catalog, l.object.Name, []contract.DataEdit{duplicate}); !errors.Is(e, contract.ErrDataConflict) {
		t.Fatal("duplicate insert was accepted", e)
	}
	page = write184Page(t, l, `{"filter":{"pk":"write184"}}`)
	original, _ = write184Row(t, l, page, "2")
	write184Apply(t, l, write184Edit("delete", original, nil))
	missing := nativeDo(t, c, "GetItem", map[string]any{"TableName": "write184", "Key": map[string]any{"pk": map[string]string{"S": "write184"}, "sk": map[string]string{"N": "2"}}, "ConsistentRead": true})
	if strings.Contains(string(missing.Body), `"Item"`) {
		t.Fatal("delete did not remove original")
	}
	page = write184Page(t, l, `{"filter":{"pk":"write184"}}`)
	original, full = write184Row(t, l, page, "3")
	keyChange := contract.DataValue{Kind: contract.JSON, Text: `{"pk":"write184","sk":6}`}
	write184Apply(t, l, write184Edit("update", original, map[string]contract.DataValue{"key": keyChange, "document": {Kind: contract.JSON, Text: write184Document(t, full, "migrated")}}))
	moved := nativeDo(t, c, "GetItem", map[string]any{"TableName": "write184", "Key": map[string]any{"pk": map[string]string{"S": "write184"}, "sk": map[string]string{"N": "6"}}, "ConsistentRead": true})
	old := nativeDo(t, c, "GetItem", map[string]any{"TableName": "write184", "Key": map[string]any{"pk": map[string]string{"S": "write184"}, "sk": map[string]string{"N": "3"}}, "ConsistentRead": true})
	if !strings.Contains(string(moved.Body), "migrated") || strings.Contains(string(old.Body), `"Item"`) {
		t.Fatal("atomic key migration", string(moved.Body), string(old.Body))
	}
	page = write184Page(t, l, `{"filter":{"pk":"write184"}}`)
	original, full = write184Row(t, l, page, "4")
	plan, e := l.Runtime().PreviewEdits(t.Context(), l.object.ProfileID, l.object.Catalog, l.object.Name, []contract.DataEdit{write184Edit("update", original, map[string]contract.DataValue{"document": {Kind: contract.JSON, Text: write184Document(t, full, "planned")}})})
	if e != nil {
		t.Fatal("source-change preview", e)
	}
	nativeDo(t, c, "UpdateItem", map[string]any{"TableName": "write184", "Key": map[string]any{"pk": map[string]string{"S": "write184"}, "sk": map[string]string{"N": "4"}}, "UpdateExpression": "SET payload=:v", "ExpressionAttributeValues": map[string]any{":v": map[string]string{"S": "changed after preview"}}})
	if _, e = l.Runtime().SubmitEdits(t.Context(), l.object.ProfileID, l.object.Catalog, l.object.Name, plan); !errors.Is(e, contract.ErrDataConflict) {
		t.Fatal("changed source was written", e)
	}
	_ = plan.Close()
	if !reflect.DeepEqual(l.Runtime().Capabilities.EditableTables, true) {
		t.Fatal("write capability changed after conflict")
	}
}

func TestDynamoDBNativeGridWriteUnknownReceiptBlocksReplay(t *testing.T) {
	f := writeFixture(t)
	direct, e := Open(t.Context(), config(f), f.Secret, f.Token)
	if e != nil {
		t.Fatal(e)
	}
	defer direct.Close()
	nativeDo(t, direct, "PutItem", map[string]any{"TableName": "write184", "Item": write184Item("write184", 7, "unknown before"), "ConditionExpression": "attribute_not_exists(pk)"})
	var dropped atomic.Bool
	proxy := httptest.NewServer(forward179(t, f, func(w http.ResponseWriter, req *http.Request, raw []byte, _ int, _ []byte) bool {
		var body struct {
			TableName string `json:"TableName"`
		}
		_ = json.Unmarshal(raw, &body)
		if strings.HasSuffix(req.Header.Get("X-Amz-Target"), ".PutItem") && body.TableName == "write184" && dropped.CompareAndSwap(false, true) {
			drop179(w)
			return true
		}
		return false
	}))
	defer proxy.Close()
	cfg := config(f)
	cfg.Endpoint = proxy.URL
	s := session179(t, 1841, cfg, f.Secret, f.Token)
	lease, e := s.ReserveDataDocument(s.Namespace("").Object("table", "write184"))
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Close()
	l := lease.(*dataLease)
	page := write184Page(t, l, `{"filter":{"pk":"write184"}}`)
	original, full := write184Row(t, l, page, "7")
	updated := write184Document(t, full, "unknown applied")
	plan, e := l.Runtime().PreviewEdits(t.Context(), l.object.ProfileID, l.object.Catalog, l.object.Name, []contract.DataEdit{write184Edit("update", original, map[string]contract.DataValue{"document": {Kind: contract.JSON, Text: updated}})})
	if e != nil {
		t.Fatal("preview", e)
	}
	result, e := l.Runtime().SubmitEdits(t.Context(), l.object.ProfileID, l.object.Catalog, l.object.Name, plan)
	_ = plan.Close()
	if !errors.Is(e, contract.ErrDataCommitUncertain) || result == nil || !result.CommitUncertain || !dropped.Load() || !l.writeBlocked || result.Sequential == nil || result.Sequential.Statements[0].State != contract.DataWriteUnknown {
		t.Fatalf("unknown write was not retained: err=%v result=%+v dropped=%v blocked=%v", e, result, dropped.Load(), l.writeBlocked)
	}
	if _, e = l.Runtime().PreviewEdits(t.Context(), l.object.ProfileID, l.object.Catalog, l.object.Name, []contract.DataEdit{write184Edit("update", original, map[string]contract.DataValue{"document": {Kind: contract.JSON, Text: updated}})}); !errors.Is(e, contract.ErrDataCommitUncertain) {
		t.Fatalf("replay was not blocked: %v", e)
	}
	read := nativeDo(t, direct, "GetItem", map[string]any{"TableName": "write184", "Key": map[string]any{"pk": map[string]string{"S": "write184"}, "sk": map[string]string{"N": "7"}}, "ConsistentRead": true})
	if !strings.Contains(string(read.Body), "unknown applied") {
		t.Fatal("unknown native write was not applied", string(read.Body))
	}
}
