package dynamodb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func valuesFixture(t *testing.T) nativeFixture {
	t.Helper()
	if os.Getenv("NYADB_DYNAMODB_VALUES_IT") != "1" {
		t.Skip("owned native value fixture required")
	}
	return metadataFixture(t)
}
func typedEqual(a, b []byte) bool {
	var x, y any
	if decodeNativeJSON(a, &x, DocumentLimit) != nil || decodeNativeJSON(b, &y, DocumentLimit) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}
func key177(pk string, sk string) map[string]any {
	return map[string]any{"pk": map[string]string{"S": pk}, "sk": map[string]string{"N": sk}}
}
func query177(t *testing.T, table, pk string, filter bool) Request {
	t.Helper()
	v := map[string]any{"TableName": table, "KeyConditionExpression": "pk=:pk", "ExpressionAttributeValues": map[string]any{":pk": map[string]string{"S": pk}}, "ConsistentRead": true}
	if filter {
		v["FilterExpression"] = "attribute_exists(#keep)"
		v["ExpressionAttributeNames"] = map[string]string{"#keep": "keep"}
	}
	return nativeRequest(t, "Query", v)
}

func TestDynamoDBNativeValuesAndPageIdentity(t *testing.T) {
	f := valuesFixture(t)
	c, e := Open(t.Context(), config(f), f.Secret, f.Token)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	table, _, e := c.Table(t.Context(), f.Table)
	if e != nil {
		t.Fatal(e)
	}
	item := key177("values177", "9007199254740993")
	for k, v := range map[string]any{
		"_id": map[string]string{"S": "real user _id 中文"}, "gpk": map[string]string{"S": "values177"},
		"decimal": map[string]string{"N": "12345678901234567890.123456789012345678"}, "negative": map[string]string{"N": "-9007199254740993"}, "small": map[string]string{"N": "1.25"}, "minimum": map[string]string{"N": "1e-130"},
		"binary": map[string]string{"B": "AP+A"}, "empty_binary": map[string]string{"B": ""}, "empty_string": map[string]string{"S": ""}, "truth": map[string]bool{"BOOL": true}, "null": map[string]bool{"NULL": true},
		"strings": map[string]any{"SS": []string{"中文", "a"}}, "numbers": map[string]any{"NS": []string{"1.25", "9007199254740993"}}, "binaries": map[string]any{"BS": []string{"AA==", "/w=="}},
		"collision": map[string]any{"M": map[string]any{typeTag: map[string]any{"M": map[string]any{"version": map[string]string{"N": "1"}, "type": map[string]string{"S": "binary"}, "value": map[string]string{"S": "AA=="}}}}},
		"list":      map[string]any{"L": []any{map[string]any{"M": map[string]any{"nested": map[string]string{"N": "9007199254740993"}}}, map[string]bool{"NULL": true}, map[string]bool{"BOOL": false}}},
	} {
		item[k] = v
	}
	var deep any = map[string]string{"N": "9007199254740993"}
	for depth := 0; depth < 31; depth++ {
		deep = map[string]any{"M": map[string]any{"child": deep}}
	}
	item["deep"] = deep
	insert := nativeDo(t, c, "PutItem", map[string]any{"TableName": f.Table, "Item": item, "ConditionExpression": "attribute_not_exists(pk)"})
	original := nativeDo(t, c, "GetItem", map[string]any{"TableName": f.Table, "Key": key177("values177", "9007199254740993"), "ConsistentRead": true})
	raw := object(original.Body)["Item"]
	doc, e := ItemDocument(raw)
	if e != nil {
		t.Fatal(e)
	}
	var document map[string]any
	if decodeNativeJSON(doc, &document, DocumentLimit) != nil {
		t.Fatal("invalid document")
	}
	if document["_id"] != "real user _id 中文" {
		t.Fatal("native user _id overwritten")
	}
	for field, kind := range map[string]string{"sk": "number", "decimal": "number", "negative": "number", "binary": "binary", "strings": "stringSet", "numbers": "numberSet", "binaries": "binarySet", "collision": "map"} {
		m, ok := document[field].(map[string]any)
		if !ok {
			t.Fatal("native type envelope missing", field)
		}
		k, _, ok := tagParts(m)
		if !ok || k != kind {
			t.Fatal("native type lost", field)
		}
	}
	encoded, e := DocumentItem(doc)
	if e != nil || !typedEqual(encoded, raw) {
		t.Fatal("native attribute roundtrip changed", e)
	}
	key, e := ItemKey(table, raw)
	expected, _ := json.Marshal(key177("values177", "9007199254740993"))
	if e != nil || !typedEqual(key, expected) {
		t.Fatal("exact primary key lost", e)
	}
	document["pk"] = "values177_copy"
	document["_id"] = "edited user _id 中文"
	edited, _ := json.Marshal(document)
	copied, e := DocumentItem(edited)
	if e != nil {
		t.Fatal(e)
	}
	badItem := key177("depth177bad", "1")
	badItem["deep"] = map[string]any{"M": map[string]any{"child": deep}}
	badBytes, _ := json.Marshal(badItem)
	if _, err := ItemDocument(badBytes); err == nil {
		t.Fatal("33-level logical document accepted")
	}
	rejectedDepth, err := c.Do(t.Context(), nativeRequest(t, "PutItem", map[string]any{"TableName": f.Table, "Item": badItem}))
	var depthError *NativeError
	if !errors.As(err, &depthError) || depthError.Code != "ValidationException" || rejectedDepth.WriteOutcomeUnknown {
		t.Fatal("native excessive depth was not rejected", err)
	}
	var invalidNumberReceipts []Receipt
	for _, number := range []string{"NaN", "1e126", "1e-131", "123456789012345678901234567890123456789"} {
		invalidDocument, _ := json.Marshal(map[string]any{"pk": "invalid177", "sk": 1, "number": tagged("number", number)})
		if _, err := DocumentItem(invalidDocument); err == nil {
			t.Fatal("invalid decimal accepted", number)
		}
		bad := key177("invalid177", "1")
		bad["number"] = map[string]string{"N": number}
		receipt, err := c.Do(t.Context(), nativeRequest(t, "PutItem", map[string]any{"TableName": f.Table, "Item": bad}))
		var nativeError *NativeError
		if !errors.As(err, &nativeError) || nativeError.Code != "ValidationException" || receipt.WriteOutcomeUnknown {
			t.Fatal("native numeric bounds", number, err)
		}
		invalidNumberReceipts = append(invalidNumberReceipts, receipt)
	}
	copyReceipt := nativeDo(t, c, "PutItem", map[string]any{"TableName": f.Table, "Item": copied, "ConditionExpression": "attribute_not_exists(pk)"})
	copyRead := nativeDo(t, c, "GetItem", map[string]any{"TableName": f.Table, "Key": key177("values177_copy", "9007199254740993"), "ConsistentRead": true})
	if !typedEqual(object(copyRead.Body)["Item"], copied) || !typedEqual(key, expected) {
		t.Fatal("edited document lost user fields or changed captured original key")
	}
	for n := 1; n <= 4; n++ {
		row := key177("page177", strconv.Itoa(n))
		row["gpk"] = map[string]string{"S": "page177"}
		if n == 4 {
			row["keep"] = map[string]bool{"BOOL": true}
		}
		nativeDo(t, c, "PutItem", map[string]any{"TableName": f.Table, "Item": row, "ConditionExpression": "attribute_not_exists(pk)"})
	}
	request := query177(t, f.Table, "page177", true)
	reader, e := NewItemReader(c, table, request)
	if e != nil {
		t.Fatal(e)
	}
	request.Body[0] = 'x'
	filtered, e := reader.Read(t.Context(), nil, 1)
	if e != nil || len(filtered.Records) != 1 || len(filtered.Receipts) != 5 || filtered.Evaluated != 4 {
		t.Fatal("empty filtered native pages lost continuation", e, len(filtered.Records), len(filtered.Receipts))
	}
	if !bytes.Contains(filtered.Records[0].Key, []byte(`"4"`)) || !filtered.Records[0].Complete {
		t.Fatal("filtered original key")
	}
	plain, e := NewItemReader(c, table, query177(t, f.Table, "page177", false))
	if e != nil {
		t.Fatal(e)
	}
	first, e := plain.Read(t.Context(), nil, 2)
	if e != nil || len(first.Records) != 2 || first.Next == nil || first.Complete {
		t.Fatal("native page continuation missing", e)
	}
	boundary := first.Next.NativeKey()
	boundary[0] = 'x'
	second, e := plain.Read(t.Context(), first.Next.Clone(), 2)
	if e != nil || len(second.Records) != 2 {
		t.Fatal("native continuation corrupted", e)
	}
	if second.Next != nil {
		end, e := plain.Read(t.Context(), second.Next, 2)
		if e != nil || !end.Complete || len(end.Records) != 0 {
			t.Fatal("native end not observed", e)
		}
	}
	foreign, _ := NewItemReader(c, table, query177(t, f.Table, "values177", false))
	if page, e := foreign.Read(t.Context(), first.Next, 2); !errors.Is(e, ErrInvalid) || len(page.Receipts) != 0 {
		t.Fatal("foreign selection cursor submitted", e)
	}
	other, e := Open(t.Context(), config(f), f.Secret, f.Token)
	if e != nil {
		t.Fatal(e)
	}
	otherReader, _ := NewItemReader(other, table, query177(t, f.Table, "page177", false))
	if page, e := otherReader.Read(t.Context(), first.Next, 2); !errors.Is(e, ErrInvalid) || len(page.Receipts) != 0 {
		t.Fatal("foreign client cursor submitted")
	}
	other.Close()
	idxBody := map[string]any{"TableName": f.Table, "IndexName": "by_group", "KeyConditionExpression": "gpk=:g", "ExpressionAttributeValues": map[string]any{":g": map[string]string{"S": "page177"}}, "ScanIndexForward": false}
	idx, e := NewItemReader(c, table, nativeRequest(t, "Query", idxBody))
	if e != nil {
		t.Fatal(e)
	}
	idxFirst, e := idx.Read(t.Context(), nil, 2)
	if e != nil || idxFirst.Next == nil || len(idxFirst.Records) != 2 || !bytes.Contains(idxFirst.Records[0].Key, []byte(`"4"`)) {
		t.Fatal("descending secondary index", e)
	}
	idxNext, e := idx.Read(t.Context(), idxFirst.Next, 2)
	if e != nil || len(idxNext.Records) != 2 {
		t.Fatal("typed index continuation", e)
	}
	meta, _, e := c.Table(t.Context(), "metadata176")
	if e != nil {
		t.Fatal(e)
	}
	partial, e := NewItemReader(c, meta, nativeRequest(t, "Query", map[string]any{"TableName": meta.Name, "IndexName": "only_keys", "KeyConditionExpression": "gpk=:g", "ExpressionAttributeValues": map[string]any{":g": map[string]string{"S": "group"}}}))
	if e != nil {
		t.Fatal(e)
	}
	projected, e := partial.Read(t.Context(), nil, 1)
	if e != nil || len(projected.Records) != 1 || projected.Records[0].Complete {
		t.Fatal("partial index row advertised as complete", e)
	}
	scan, e := NewItemReader(c, table, nativeRequest(t, "Scan", map[string]any{"TableName": f.Table, "ConsistentRead": true, "FilterExpression": "pk=:pk", "ExpressionAttributeValues": map[string]any{":pk": map[string]string{"S": "page177"}}}))
	if e != nil {
		t.Fatal(e)
	}
	scanned, e := scan.Read(t.Context(), nil, 10)
	if e != nil || !scanned.Complete || len(scanned.Records) != 4 {
		t.Fatal("filtered native scan", e)
	}
	clone := first.Records[0].Clone()
	first.Records[0].Native[0] = 'x'
	first.Records[0].Document[0] = 'x'
	first.Records[0].Key[0] = 'x'
	if !json.Valid(clone.Native) || !json.Valid(clone.Document) || !json.Valid(clone.Key) {
		t.Fatal("record clone aliases original")
	}
	saveEvidence(t, f, "native-values177", map[string]any{"insert": insert, "native_depth32": true, "invalid_number_receipts": invalidNumberReceipts, "native_depth33_rejection": rejectedDepth, "original": original, "document": doc, "key": key, "copy_receipt": copyReceipt, "copy_read": copyRead, "encoded": encoded, "filtered": filtered, "page_one_records": []ItemRecord{clone, first.Records[1]}, "page_two": second, "index_first": idxFirst, "index_next": idxNext, "projected": projected, "scan": scanned, "foreign_cursor_rejected_before_io": true, "user_id_preserved": true, "no_native_float_conversion": true})
}

func TestDynamoDBNativeBinaryKeyAndRecreation(t *testing.T) {
	f := valuesFixture(t)
	schema := map[string]any{"TableName": "values177binary", "AttributeDefinitions": []any{map[string]string{"AttributeName": "_id", "AttributeType": "B"}}, "KeySchema": []any{map[string]string{"AttributeName": "_id", "KeyType": "HASH"}}, "BillingMode": "PAY_PER_REQUEST"}
	fixtureAdmin(t, f, "CreateTable", schema)
	defer fixtureAdmin(t, f, "DeleteTable", map[string]string{"TableName": "values177binary"})
	c, e := Open(t.Context(), config(f), f.Secret, f.Token)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	table, _, e := c.Table(t.Context(), "values177binary")
	if e != nil {
		t.Fatal(e)
	}
	item := map[string]any{"_id": map[string]string{"B": "AP+A"}, "value": map[string]string{"N": "9007199254740993"}}
	nativeDo(t, c, "PutItem", map[string]any{"TableName": table.Name, "Item": item})
	reader, e := NewItemReader(c, table, nativeRequest(t, "Scan", map[string]any{"TableName": table.Name, "ConsistentRead": true}))
	if e != nil {
		t.Fatal(e)
	}
	page, e := reader.Read(t.Context(), nil, 1)
	if e != nil || len(page.Records) != 1 {
		t.Fatal("native binary identity", e)
	}
	key, e := ItemKey(table, page.Records[0].Native)
	if e != nil || !bytes.Contains(key, []byte(`"B":"AP+A"`)) {
		t.Fatal("binary native _id key overwritten", e)
	}
	fixtureAdmin(t, f, "DeleteTable", map[string]string{"TableName": table.Name})
	schema["AttributeDefinitions"] = []any{map[string]string{"AttributeName": "replacement", "AttributeType": "S"}}
	schema["KeySchema"] = []any{map[string]string{"AttributeName": "replacement", "KeyType": "HASH"}}
	fixtureAdmin(t, f, "CreateTable", schema)
	stale, e := reader.Read(t.Context(), page.Next, 1)
	if !errors.Is(e, ErrMetadataChanged) || stale.Records != nil || len(stale.Receipts) != 1 {
		t.Fatal("recreated table continued old read", e)
	}
	saveEvidence(t, f, "native-values177-binary", map[string]any{"page": page, "key": key, "stale_receipts": stale.Receipts, "actual_recreation_rejected": true})
}

func TestDynamoDBNativeValuePageFaults(t *testing.T) {
	f := valuesFixture(t)
	for _, mode := range []string{"repeated_key", "wrong_key_type", "missing_count", "oversized_count", "invalid_attribute", "cancel", "close"} {
		t.Run(mode, func(t *testing.T) {
			var mu sync.Mutex
			var originals []json.RawMessage
			var queries atomic.Int32
			var boundary json.RawMessage
			arrived, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, e := io.ReadAll(r.Body)
				if e != nil {
					return
				}
				req, e := http.NewRequestWithContext(r.Context(), "POST", f.Endpoint+"/", bytes.NewReader(raw))
				if e != nil {
					t.Error(e)
					return
				}
				req.Header = r.Header.Clone()
				res, e := http.DefaultClient.Do(req)
				if e != nil {
					t.Error(e)
					return
				}
				defer res.Body.Close()
				body, e := io.ReadAll(res.Body)
				if e != nil {
					t.Error(e)
					return
				}
				if r.Header.Get("X-Amz-Target") == "DynamoDB_20120810.Query" {
					n := queries.Add(1)
					mu.Lock()
					originals = append(originals, bytes.Clone(body))
					mu.Unlock()
					v := object(body)
					switch mode {
					case "repeated_key":
						mu.Lock()
						if n == 1 {
							boundary = bytes.Clone(v["LastEvaluatedKey"])
						} else {
							v["LastEvaluatedKey"] = bytes.Clone(boundary)
						}
						mu.Unlock()
					case "wrong_key_type":
						v["LastEvaluatedKey"] = json.RawMessage(`{"pk":{"S":"original 中文"},"sk":{"S":"2"}}`)
					case "missing_count":
						delete(v, "Count")
					case "oversized_count":
						v["ScannedCount"] = json.RawMessage("9007199254740993")
					case "invalid_attribute":
						v["Items"] = json.RawMessage(`[{"pk":{"S":"original 中文"},"sk":{"N":"2"},"bad":{"N":"nan"}}]`)
						v["Count"] = json.RawMessage("1")
					case "cancel", "close":
						close(arrived)
						<-release
					}
					body, _ = json.Marshal(v)
				}
				w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
				w.WriteHeader(res.StatusCode)
				_, _ = w.Write(body)
			}))
			defer proxy.Close()
			defer unblock()
			cfg := config(f)
			cfg.Endpoint = proxy.URL
			c, e := Open(t.Context(), cfg, f.Secret, f.Token)
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			table, _, e := c.Table(t.Context(), f.Table)
			if e != nil {
				t.Fatal(e)
			}
			request := query177(t, f.Table, "original 中文", mode == "repeated_key")
			if mode == "repeated_key" {
				var b map[string]any
				_ = json.Unmarshal(request.Body, &b)
				b["FilterExpression"] = "attribute_exists(#missing)"
				b["ExpressionAttributeNames"] = map[string]string{"#missing": "does_not_exist"}
				request = nativeRequest(t, "Query", b)
			}
			reader, e := NewItemReader(c, table, request)
			if e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			type result struct {
				page ItemPage
				err  error
			}
			done := make(chan result, 1)
			go func() { page, e := reader.Read(ctx, nil, 1); done <- result{page, e} }()
			if mode == "cancel" || mode == "close" {
				select {
				case <-arrived:
				case <-time.After(15 * time.Second):
					t.Fatal("native query did not arrive")
				}
				if mode == "cancel" {
					cancel()
				} else {
					c.Close()
				}
				unblock()
			}
			var resultValue result
			select {
			case resultValue = <-done:
			case <-time.After(15 * time.Second):
				t.Fatal("native reader did not settle")
			}
			if resultValue.err == nil || resultValue.page.Records != nil || resultValue.page.Next != nil || resultValue.page.Complete {
				t.Fatal("partial invalid page published", resultValue.err)
			}
			if queries.Load() > 2 {
				t.Fatal("repeated page not bounded")
			}
			mu.Lock()
			native := append([]json.RawMessage(nil), originals...)
			mu.Unlock()
			if len(native) == 0 {
				t.Fatal("fault has no native response")
			}
			saveEvidence(t, f, "native-values177-fault-"+mode, map[string]any{"native_replies": native, "receipts": resultValue.page.Receipts, "queries": queries.Load(), "no_partial_rows": true, "fault_after_native_response": true})
		})
	}
}
