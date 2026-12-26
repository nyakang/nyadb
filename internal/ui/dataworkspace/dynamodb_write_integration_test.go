package dataworkspace

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestDynamoDBGridCompleteRowWriteConfirmation(t *testing.T) {
	f := dynamoGridFixtureFor(t)
	s, h, _ := dynamoGridState(t, f)
	object := h.Namespace("").Object("table", "grid182")
	nativeDynamoGrid(t, f, "PutItem", map[string]any{"TableName": "grid182", "Item": map[string]any{"pk": map[string]string{"S": "uiwrite184"}, "sk": map[string]string{"N": "1"}, "_id": map[string]string{"S": "ui user id"}, "payload": map[string]string{"S": "before"}}, "ConditionExpression": "attribute_not_exists(pk)"})
	d := s.OpenObject(18401, object, h.Capabilities())
	d.limit = 20
	readDynamoGrid(t, s, d, `{"filter":{"pk":"uiwrite184"}}`)
	if !d.editable() || !d.capabilities.EditableTables || d.page.Editable == nil || !*d.page.Editable {
		t.Fatal("complete base row is not editable")
	}
	// Use the production complete-row path so the draft carries a values-mode
	// snapshot rather than the bounded page fingerprint alone.
	s.ReplaceRecord(ui.Services{}, d, 0)
	waitDynamoGrid(t, s, func() bool { return !d.edit.Busy })
	key := mysqlDataRowKey(d, 0)
	draft := d.edit.Drafts[key]
	if draft == nil || draft.Original == nil || draft.Original.Mode != "values" {
		t.Fatal("complete replacement draft missing")
	}
	var document map[string]any
	if json.Unmarshal([]byte(draft.Values["document"].Text), &document) != nil {
		t.Fatal("invalid complete document")
	}
	document["payload"] = "after UI confirmation"
	updated, _ := json.Marshal(document)
	draft.Values["document"] = contract.DataValue{Kind: contract.JSON, Text: string(updated)}
	d.edit.Batch = true
	s.saveMySQLData(ui.Services{}, d)
	wait := func(done func() bool) {
		deadline := time.Now().Add(40 * time.Second)
		for !done() && time.Now().Before(deadline) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if !done() {
			t.Fatalf("DynamoDB mutation did not settle: err=%q busy=%v open=%v drafts=%d editable=%v allows_update=%v preview=%v submit=%v", d.edit.Err, d.edit.Busy, d.mutation.open, len(d.edit.Drafts), d.editable(), d.allowsDataEdit("update"), d.boundRuntime.PreviewEdits != nil, d.boundRuntime.SubmitEdits != nil)
		}
	}
	wait(func() bool { return d.mutation.open })
	preview := d.mutation.snapshot.NativeJSON
	if preview == "" || !strings.Contains(preview, "PutItem") {
		t.Fatal("missing immutable native write preview")
	}
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, d); s.Modals(c) }, 1280, 800)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText(locales.Text("确认 DynamoDB 条目更改")) || !tt.HasText(locales.Text("DynamoDB 原生写入完整预览")) {
		t.Fatal("DynamoDB confirmation dialog missing")
	}
	if e := tt.Click(locales.Text("复制完整预览")); e != nil || tt.Clipboard() != preview {
		t.Fatal("complete preview clipboard", e)
	}
	if e := tt.Click(locales.Text("确认并提交更改")); e != nil {
		t.Fatal(e)
	}
	wait(func() bool { return !d.edit.Busy && d.mutation.results == nil })
	if d.edit.Err != "" || d.edit.Uncertain != nil || d.mutation.snapshot.NativeJSON == "" {
		t.Fatal("DynamoDB write result", d.edit.Err)
	}
	if d.nativeReceipt.JSON == "" {
		t.Fatal("successful DynamoDB write receipt was not retained")
	}
	d.nativeReceipt.Open = true
	tt.Frame()
	if !tt.HasText(locales.Text("DynamoDB 原生写入回执")) {
		t.Fatal("DynamoDB receipt modal missing")
	}
	if e := tt.Click(locales.Text("复制完整回执")); e != nil || tt.Clipboard() != d.nativeReceipt.JSON {
		t.Fatal("DynamoDB receipt clipboard", e)
	}
	d.nativeReceipt.Open = false
	read := nativeDynamoGrid(t, f, "GetItem", map[string]any{"TableName": "grid182", "Key": map[string]any{"pk": map[string]string{"S": "uiwrite184"}, "sk": map[string]string{"N": "1"}}, "ConsistentRead": true})
	if !strings.Contains(string(read.Body), "after UI confirmation") {
		t.Fatal("UI write did not reach DynamoDB", string(read.Body))
	}
	saveDynamoGrid(t, f, "grid184-ui-write", map[string]any{"preview": preview, "native_readback": json.RawMessage(read.Body), "complete_row": true, "confirmation_clipboard": true, "public_provider": false})
}
