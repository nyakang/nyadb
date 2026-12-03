package dynamodb

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
)

type nativeFixture struct{ Endpoint, AccessKeyID, Secret, Token, Table, Evidence string }

func fixture(t *testing.T) nativeFixture {
	t.Helper()
	if os.Getenv("NYADB_DYNAMODB_NATIVE_IT") != "1" {
		t.Skip("owned real DynamoDB fixture required")
	}
	raw, e := os.ReadFile(os.Getenv("NYADB_DYNAMODB_NATIVE_FIXTURE"))
	if e != nil {
		t.Fatal(e)
	}
	var f nativeFixture
	if json.Unmarshal(raw, &f) != nil || f.Endpoint == "" || f.Table == "" || f.Evidence == "" {
		t.Fatal("invalid owned fixture")
	}
	return f
}
func config(f nativeFixture) connections.DynamoDBConfig {
	return connections.DynamoDBConfig{Endpoint: f.Endpoint, Region: "us-east-1", AccessKeyID: f.AccessKeyID, ConnectTimeoutSeconds: 3, RequestTimeoutSeconds: 10}
}
func nativeRequest(t *testing.T, operation string, body any) Request {
	t.Helper()
	raw, e := json.Marshal(body)
	if e != nil {
		t.Fatal(e)
	}
	return Request{Operation: operation, Body: raw}
}
func nativeDo(t *testing.T, c *Client, operation string, body any) Receipt {
	t.Helper()
	r, e := c.Do(t.Context(), nativeRequest(t, operation, body))
	if e != nil {
		t.Fatal(operation, e)
	}
	if !r.Submitted || !r.ResponseComplete || r.WriteOutcomeUnknown {
		t.Fatal("incomplete native receipt", operation)
	}
	return r
}
func object(raw []byte) map[string]json.RawMessage {
	var v map[string]json.RawMessage
	_ = json.Unmarshal(raw, &v)
	return v
}
func saveEvidence(t *testing.T, f nativeFixture, name string, v any) {
	t.Helper()
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.Evidence, name+".json"), b, 0600); e != nil {
		t.Fatal(e)
	}
}
func TestDynamoDBNativeTypedRequestsAndConflicts(t *testing.T) {
	f := fixture(t)
	c, e := Open(t.Context(), config(f), f.Secret, f.Token)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()

	fixtureTypes := nativeDo(t, c, "GetItem", map[string]any{"TableName": f.Table, "Key": map[string]any{"pk": map[string]string{"S": "moved 中文"}, "sk": map[string]string{"N": "9007199254740993"}}, "ConsistentRead": true})
	if len(object(fixtureTypes.Body)["Item"]) == 0 {
		t.Fatal("native typed fixture missing")
	}
	describe := nativeDo(t, c, "DescribeTable", map[string]any{"TableName": f.Table})
	if len(object(describe.Body)["Table"]) == 0 {
		t.Fatal("missing native metadata")
	}
	key := map[string]any{"pk": map[string]string{"S": "client175"}, "sk": map[string]string{"N": "9007199254740993"}}
	item := map[string]any{"pk": key["pk"], "sk": key["sk"], "exact": map[string]string{"N": "12345678901234567890.123456789012345678"}, "binary": map[string]string{"B": "AP+A"}, "set": map[string]any{"SS": []string{"中文", "native"}}, "value": map[string]string{"S": "original"}}
	insert := nativeDo(t, c, "PutItem", map[string]any{"TableName": f.Table, "Item": item, "ConditionExpression": "attribute_not_exists(pk)"})
	read := nativeDo(t, c, "GetItem", map[string]any{"TableName": f.Table, "Key": key, "ConsistentRead": true})
	got := object(object(read.Body)["Item"])
	for _, name := range []string{"pk", "sk", "exact", "binary", "value"} {
		expected, _ := json.Marshal(item[name])
		if !bytes.Equal(bytes.TrimSpace(got[name]), expected) {
			var a, b any
			_ = json.Unmarshal(got[name], &a)
			_ = json.Unmarshal(expected, &b)
			aa, _ := json.Marshal(a)
			bb, _ := json.Marshal(b)
			if !bytes.Equal(aa, bb) {
				t.Fatal("native attribute changed", name)
			}
		}
	}
	rejected, e := c.Do(t.Context(), nativeRequest(t, "PutItem", map[string]any{"TableName": f.Table, "Item": item, "ConditionExpression": "attribute_not_exists(pk)"}))
	var rejection *NativeError
	if !errors.As(e, &rejection) || rejection.Code != "ConditionalCheckFailedException" || rejected.WriteOutcomeUnknown || !rejected.ResponseComplete || !c.Alive() {
		t.Fatal("conditional rejection did not preserve usable session", e)
	}
	original := nativeDo(t, c, "GetItem", map[string]any{"TableName": f.Table, "Key": key, "ConsistentRead": true})
	if !bytes.Equal(original.Body, read.Body) {
		t.Fatal("conflict changed original native item")
	}
	destination := map[string]any{}
	for k, v := range item {
		destination[k] = v
	}
	destination["pk"] = map[string]string{"S": "client175_moved"}
	move := nativeDo(t, c, "TransactWriteItems", map[string]any{"TransactItems": []any{map[string]any{"Put": map[string]any{"TableName": f.Table, "Item": destination, "ConditionExpression": "attribute_not_exists(pk)"}}, map[string]any{"Delete": map[string]any{"TableName": f.Table, "Key": key, "ConditionExpression": "attribute_exists(pk)"}}}})
	absent := nativeDo(t, c, "GetItem", map[string]any{"TableName": f.Table, "Key": key, "ConsistentRead": true})
	if _, ok := object(absent.Body)["Item"]; ok {
		t.Fatal("atomic move retained old key")
	}
	movedKey := map[string]any{"pk": destination["pk"], "sk": key["sk"]}
	moved := nativeDo(t, c, "GetItem", map[string]any{"TableName": f.Table, "Key": movedKey, "ConsistentRead": true})
	if len(object(moved.Body)["Item"]) == 0 {
		t.Fatal("atomic move lost destination")
	}
	update := nativeDo(t, c, "UpdateItem", map[string]any{"TableName": f.Table, "Key": movedKey, "ConditionExpression": "attribute_exists(pk)", "UpdateExpression": "SET #v=:v", "ExpressionAttributeNames": map[string]string{"#v": "value"}, "ExpressionAttributeValues": map[string]any{":v": map[string]string{"S": "updated"}}, "ReturnValues": "ALL_NEW"})
	if !bytes.Contains(update.Body, []byte(`"updated"`)) {
		t.Fatal("native update not observed")
	}
	malformed, e := c.Do(t.Context(), Request{Operation: "PutItem", Body: json.RawMessage(`{"TableName":"one","TableName":"two"}`)})
	if !errors.Is(e, ErrInvalid) || malformed.Submitted {
		t.Fatal("duplicate request sent")
	}
	q := nativeDo(t, c, "Query", map[string]any{"TableName": f.Table, "KeyConditionExpression": "pk=:pk", "ExpressionAttributeValues": map[string]any{":pk": map[string]string{"S": "original 中文"}}, "Limit": 1, "ConsistentRead": true})
	if len(object(q.Body)["LastEvaluatedKey"]) == 0 {
		t.Fatal("typed continuation lost")
	}

	scan := nativeDo(t, c, "Scan", map[string]any{"TableName": f.Table, "Limit": 1, "ConsistentRead": true})
	if len(object(scan.Body)["Items"]) == 0 {
		t.Fatal("native scan empty")
	}
	batch := nativeDo(t, c, "BatchGetItem", map[string]any{"RequestItems": map[string]any{f.Table: map[string]any{"Keys": []any{movedKey}, "ConsistentRead": true}}})
	if len(object(batch.Body)["Responses"]) == 0 {
		t.Fatal("native batch response missing")
	}
	conflictKey := map[string]any{"pk": map[string]string{"S": "original 中文"}, "sk": map[string]string{"N": "2"}}
	transactionRejection, e := c.Do(t.Context(), nativeRequest(t, "TransactWriteItems", map[string]any{"TransactItems": []any{map[string]any{"Put": map[string]any{"TableName": f.Table, "Item": destination, "ConditionExpression": "attribute_not_exists(pk)"}}, map[string]any{"Delete": map[string]any{"TableName": f.Table, "Key": conflictKey, "ConditionExpression": "attribute_exists(pk)"}}}}))
	if !errors.As(e, &rejection) || rejection.Code != "TransactionCanceledException" || transactionRejection.WriteOutcomeUnknown || !c.Alive() {
		t.Fatal("atomic transaction rejection uncertain", e)
	}
	retained := nativeDo(t, c, "GetItem", map[string]any{"TableName": f.Table, "Key": conflictKey, "ConsistentRead": true})
	if len(object(retained.Body)["Item"]) == 0 {
		t.Fatal("transaction conflict deleted old item")
	}
	deleteKey := map[string]any{"pk": map[string]string{"S": "client175_delete"}, "sk": key["sk"]}
	nativeDo(t, c, "PutItem", map[string]any{"TableName": f.Table, "Item": deleteKey, "ConditionExpression": "attribute_not_exists(pk)"})
	deleted := nativeDo(t, c, "DeleteItem", map[string]any{"TableName": f.Table, "Key": deleteKey, "ConditionExpression": "attribute_exists(pk)", "ReturnValues": "ALL_OLD"})
	if len(object(deleted.Body)["Attributes"]) == 0 {
		t.Fatal("delete original attributes lost")
	}
	absentDeleted := nativeDo(t, c, "GetItem", map[string]any{"TableName": f.Table, "Key": deleteKey, "ConsistentRead": true})
	if _, ok := object(absentDeleted.Body)["Item"]; ok {
		t.Fatal("native delete did not apply")
	}
	unsupported, e := c.Do(t.Context(), nativeRequest(t, "CreateTable", map[string]any{}))
	if !errors.Is(e, ErrInvalid) || unsupported.Submitted {
		t.Fatal("unsupported administration sent")
	}
	saved := insert.Clone()
	insert.Request.Body[0] = 'x'
	insert.Body[0] = 'x'
	if saved.Request.Body[0] != '{' || saved.Body[0] != '{' {
		t.Fatal("original receipt clone aliases caller")
	}
	saveEvidence(t, f, "native-client175", map[string]any{"fixture_types": json.RawMessage(fixtureTypes.Body), "scan": scan, "batch": batch, "transaction_rejection": transactionRejection, "delete": deleted, "insert": saved, "read": read, "rejection": rejected, "move": move, "moved": moved, "update": update, "pagination": q, "invalid_request_not_submitted": true, "native_attribute_precision_preserved": true, "cloud_authentication_verified": false})
}

// The proxy forwards real database responses. Only delivery of a completed
// original native write is lost or held; no database acknowledgement is forged.
func TestDynamoDBNativeLostResponseCancellationAndTLS(t *testing.T) {
	f := fixture(t)
	for _, mode := range []string{"loss", "cancel", "close", "tls", "malformed", "truncated", "redirect", "server_error", "unexpected_success"} {
		t.Run(mode, func(t *testing.T) {
			var writes atomic.Int32
			var mu sync.Mutex
			var nativeReply []byte
			completed, release := make(chan struct{}), make(chan struct{})
			var once, completedOnce sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, e := io.ReadAll(r.Body)
				if e != nil {
					return
				}
				req, e := http.NewRequestWithContext(context.Background(), "POST", f.Endpoint+"/", bytes.NewReader(raw))
				if e != nil {
					t.Error(e)
					return
				}
				req.Header = r.Header.Clone()
				response, e := http.DefaultClient.Do(req)
				if e != nil {
					t.Error("original native transport", e)
					return
				}
				defer response.Body.Close()
				body, e := io.ReadAll(response.Body)
				if e != nil {
					t.Error(e)
					return
				}
				mutation := r.Header.Get("X-Amz-Target") == "DynamoDB_20120810.PutItem"
				if mutation {
					writes.Add(1)
					mu.Lock()
					nativeReply = bytes.Clone(body)
					mu.Unlock()
					completedOnce.Do(func() { close(completed) })
					if mode == "cancel" || mode == "close" {
						<-release
					}
					if mode == "loss" || mode == "cancel" || mode == "close" {
						conn, _, e := w.(http.Hijacker).Hijack()
						if e == nil {
							conn.Close()
						}
						return
					}
				}
				status := response.StatusCode
				if mutation {
					switch mode {
					case "malformed":
						body = body[:1]
					case "truncated":
						w.Header().Set("Content-Length", strconv.Itoa(len(body)+10))
					case "redirect":
						status = 302
						w.Header().Set("Location", "/")
					case "server_error":
						status = 500
					case "unexpected_success":
						status = 201
					}
				}
				w.Header().Set("Content-Type", response.Header.Get("Content-Type"))
				w.WriteHeader(status)
				_, _ = w.Write(body)
			})
			var proxy *httptest.Server
			cfg := config(f)
			if mode == "tls" {
				proxy = httptest.NewTLSServer(handler)
				cert := proxy.Certificate()
				path := filepath.Join(t.TempDir(), "ca.pem")
				if e := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}), 0600); e != nil {
					t.Fatal(e)
				}
				cfg.CAFile = path
				cfg.TLSMode = "verify-full"
			} else {
				proxy = httptest.NewServer(handler)
			}
			defer proxy.Close()
			defer unblock()
			cfg.Endpoint = proxy.URL
			c, e := Open(t.Context(), cfg, f.Secret, f.Token)
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			key := map[string]any{"pk": map[string]string{"S": "fault175_" + mode}, "sk": map[string]string{"N": "9007199254740993"}}
			request := nativeRequest(t, "PutItem", map[string]any{"TableName": f.Table, "Item": key, "ConditionExpression": "attribute_not_exists(pk)"})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			type result struct {
				r Receipt
				e error
			}
			done := make(chan result, 1)
			go func() { r, e := c.Do(ctx, request); done <- result{r, e} }()
			select {
			case <-completed:
			case <-time.After(15 * time.Second):
				t.Fatal("native write did not complete")
			}
			if mode == "cancel" {
				cancel()
			}
			if mode == "close" {
				c.Close()
			}
			unblock()
			var outcome result
			select {
			case outcome = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("original executor did not acknowledge cancellation")
			}
			if mode == "tls" {
				if outcome.e != nil || !outcome.r.ResponseComplete || outcome.r.WriteOutcomeUnknown || !c.Alive() {
					t.Fatal("real TLS native response", outcome.e)
				}
			} else {
				if outcome.e == nil || !outcome.r.Submitted || !outcome.r.WriteOutcomeUnknown || c.Alive() {
					t.Fatal("lost native outcome not retained", outcome.e)
				}
				expectedStatus := map[string]int{"malformed": 200, "truncated": 200, "redirect": 302, "server_error": 500, "unexpected_success": 201}
				if status, ok := expectedStatus[mode]; ok && outcome.r.Status != status {
					t.Fatal("original transport status replaced", outcome.r.Status)
				}
				if mode == "truncated" && outcome.r.ResponseComplete {
					t.Fatal("truncated receipt marked complete")
				}

				again, e := c.Do(t.Context(), request)
				if !errors.Is(e, ErrRetired) || again.Submitted || writes.Load() != 1 {
					t.Fatal("retired write replayed")
				}
			}
			original, e := Open(t.Context(), config(f), f.Secret, f.Token)
			if e != nil {
				t.Fatal(e)
			}
			defer original.Close()
			read := nativeDo(t, original, "GetItem", map[string]any{"TableName": f.Table, "Key": key, "ConsistentRead": true})
			if len(object(read.Body)["Item"]) == 0 {
				t.Fatal("original native effect missing")
			}
			if mode == "tls" {
				cfg.CAFile = ""
				bad, e := Open(t.Context(), cfg, f.Secret, f.Token)
				if bad != nil {
					bad.Close()
				}
				if e == nil {
					t.Fatal("untrusted native TLS gateway accepted")
				}
				cfg.CAFile = filepath.Join(t.TempDir(), "wrong.pem")
				if e = os.WriteFile(cfg.CAFile, []byte("not a certificate"), 0600); e != nil {
					t.Fatal(e)
				}
				if _, e = Open(t.Context(), cfg, f.Secret, f.Token); !errors.Is(e, ErrTLS) {
					t.Fatal("invalid CA admitted")
				}
			}
			mu.Lock()
			ack := bytes.Clone(nativeReply)
			mu.Unlock()
			saveEvidence(t, f, "native-client175-"+mode, map[string]any{"receipt": outcome.r, "native_reply": json.RawMessage(ack), "original_native_readback": json.RawMessage(read.Body), "writes": writes.Load(), "native_database_response": true, "aws_authentication_verified": false, "tls_gateway": mode == "tls"})
		})
	}
}
