package dynamodb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

// fixtureAdmin is test-only: product metadata never enables schema mutations.
func fixtureAdmin(t *testing.T, f nativeFixture, operation string, body any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", f.Endpoint+"/", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/x-amz-json-1.0")
	req.Header.Set("X-Amz-Target", "DynamoDB_20120810."+operation)
	h := sha256.Sum256(raw)
	if err := v4.NewSigner().SignHTTP(ctx, aws.Credentials{AccessKeyID: f.AccessKeyID, SecretAccessKey: f.Secret, SessionToken: f.Token}, req, hex.EncodeToString(h[:]), "dynamodb", "us-east-1", time.Now()); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	reply, err := io.ReadAll(io.LimitReader(res.Body, ResponseLimit+1))
	if err != nil || res.StatusCode != 200 || len(reply) > ResponseLimit {
		t.Fatal(operation, "fixture administration failed", res.StatusCode, err)
	}
	return reply
}

func metadataFixture(t *testing.T) nativeFixture {
	t.Helper()
	if os.Getenv("NYADB_DYNAMODB_METADATA_IT") != "1" {
		t.Skip("owned metadata fixture required")
	}
	return fixture(t)
}

func TestDynamoDBNativeMetadata(t *testing.T) {
	f := metadataFixture(t)
	c, err := Open(t.Context(), config(f), f.Secret, f.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	names, pages, err := c.Tables(t.Context(), 1)
	if err != nil || !reflect.DeepEqual(names, []string{"metadata176", "metadata176binary", "native175"}) || len(pages) < 3 {
		t.Fatal("complete paginated native table list", names, len(pages), err)
	}
	for _, r := range pages {
		if !r.ResponseComplete || r.WriteOutcomeUnknown {
			t.Fatal("invalid list receipt")
		}
	}
	description, receipt, err := c.Table(t.Context(), "metadata176")
	if err != nil {
		t.Fatal(err)
	}
	if description.PartitionKey != (Key{"pk", "S"}) || description.SortKey == nil || *description.SortKey != (Key{"sk", "N"}) || len(description.Indexes) != 3 || description.ARN == "" || description.Created == "" {
		t.Fatal("native keys/index metadata lost", description)
	}
	index := map[string]Index{}
	for _, i := range description.Indexes {
		index[i.Name] = i
	}
	if index["by_group"].Projection != "ALL" || index["by_group"].Kind != "global" || index["by_rank"].Projection != "INCLUDE" || index["by_rank"].Kind != "local" || !reflect.DeepEqual(index["by_rank"].NonKeyAttributes, []string{"payload"}) || index["only_keys"].Projection != "KEYS_ONLY" {
		t.Fatal("native index projections lost", index)
	}
	binary, _, err := c.Table(t.Context(), "metadata176binary")
	if err != nil || binary.PartitionKey != (Key{"binary_key", "B"}) || binary.SortKey != nil {
		t.Fatal("binary key or absent sort key", err)
	}
	saved := description.Clone()
	description.Original[0] = 'x'
	description.SortKey.Name = "changed"
	description.Indexes[0].SortKey.Name = "changed"
	description.Indexes[1].NonKeyAttributes[0] = "changed"
	if saved.SortKey.Name != "sk" || saved.Indexes[0].SortKey.Name != "sk" || saved.Indexes[1].NonKeyAttributes[0] != "payload" || !json.Valid(saved.Original) {
		t.Fatal("mutable metadata alias")
	}
	if !bytes.Equal(object(receipt.Body)["Table"], saved.Original) {
		t.Fatal("original table definition replaced")
	}
	invalid, r, err := c.Table(t.Context(), "../bad")
	if !errors.Is(err, ErrInvalid) || r.Submitted || invalid.Name != "" {
		t.Fatal("invalid name submitted")
	}
	if rows, rs, e := c.Tables(t.Context(), 101); !errors.Is(e, ErrInvalid) || rows != nil || len(rs) != 0 {
		t.Fatal("unbounded page submitted")
	}
	missing, r, err := c.Table(t.Context(), "absent176")
	var native *NativeError
	if !errors.As(err, &native) || native.Code != "ResourceNotFoundException" || missing.Name != "" || !r.ResponseComplete {
		t.Fatal("absent table published", err)
	}
	deleted := fixtureAdmin(t, f, "DeleteTable", map[string]string{"TableName": "metadata176binary"})
	if absent, _, e := c.Table(t.Context(), "metadata176binary"); e == nil || absent.Name != "" {
		t.Fatal("deleted table metadata cached")
	}
	created := fixtureAdmin(t, f, "CreateTable", map[string]any{"TableName": "metadata176binary", "AttributeDefinitions": []any{map[string]string{"AttributeName": "replacement_key", "AttributeType": "S"}}, "KeySchema": []any{map[string]string{"AttributeName": "replacement_key", "KeyType": "HASH"}}, "BillingMode": "PAY_PER_REQUEST"})
	replaced, replaceReceipt, err := c.Table(t.Context(), "metadata176binary")
	if err != nil || replaced.PartitionKey != (Key{"replacement_key", "S"}) || bytes.Equal(replaced.Original, binary.Original) {
		t.Fatal("same name recreation reused old native metadata", err)
	}
	saveEvidence(t, f, "native-metadata176", map[string]any{"names": names, "pages": pages, "table": saved, "table_receipt": receipt, "binary_before": binary, "delete_reply": deleted, "create_reply": created, "replacement": replaced, "replacement_receipt": replaceReceipt, "no_cache": true, "cloud_authentication_verified": false, "snapshot_or_incarnation_guarantee": false})
}

func TestDynamoDBNativeMetadataFaults(t *testing.T) {
	f := metadataFixture(t)
	for _, mode := range []string{"repeated_cursor", "missing_list", "wrong_table", "missing_key_type", "bad_projection", "cancel", "close"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			var mu sync.Mutex
			var originals []json.RawMessage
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
				n := calls.Add(1)
				if n > 1 {
					mu.Lock()
					originals = append(originals, bytes.Clone(body))
					mu.Unlock()
					v := object(body)
					switch mode {
					case "repeated_cursor":
						v["LastEvaluatedTableName"] = json.RawMessage(`"metadata176"`)
					case "missing_list":
						delete(v, "TableNames")
					case "wrong_table", "missing_key_type", "bad_projection":
						table := object(v["Table"])
						if mode == "wrong_table" {
							table["TableName"] = json.RawMessage(`"foreign176"`)
						}
						if mode == "missing_key_type" {
							delete(table, "AttributeDefinitions")
						}
						if mode == "bad_projection" {
							var indexes []map[string]json.RawMessage
							_ = json.Unmarshal(table["GlobalSecondaryIndexes"], &indexes)
							indexes[0]["Projection"] = json.RawMessage(`{"ProjectionType":"INVALID"}`)
							table["GlobalSecondaryIndexes"], _ = json.Marshal(indexes)
						}
						v["Table"], _ = json.Marshal(table)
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
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			type outcome struct {
				rows     []string
				table    Table
				receipts []Receipt
				err      error
			}
			done := make(chan outcome, 1)
			go func() {
				var o outcome
				if strings.Contains(mode, "table") || mode == "missing_key_type" || mode == "bad_projection" {
					var r Receipt
					o.table, r, o.err = c.Table(ctx, "metadata176")
					o.receipts = []Receipt{r}
				} else {
					o.rows, o.receipts, o.err = c.Tables(ctx, 1)
				}
				done <- o
			}()
			if mode == "cancel" || mode == "close" {
				select {
				case <-arrived:
				case <-time.After(15 * time.Second):
					t.Fatal("native read not received")
				}
				if mode == "cancel" {
					cancel()
				} else {
					c.Close()
				}
				unblock()
			}
			var o outcome
			select {
			case o = <-done:
			case <-time.After(15 * time.Second):
				t.Fatal("native read did not settle")
			}
			if o.err == nil || o.rows != nil || o.table.Name != "" || len(o.receipts) == 0 {
				t.Fatal("partial or foreign metadata published", o.err)
			}
			if mode != "cancel" && mode != "close" && !errors.Is(o.err, ErrProtocol) {
				t.Fatal("unexpected metadata fault", o.err)
			}
			if calls.Load() > 3 {
				t.Fatal("metadata loop replayed", calls.Load())
			}
			mu.Lock()
			observed := append([]json.RawMessage(nil), originals...)
			mu.Unlock()
			if len(observed) == 0 {
				t.Fatal("no original native reply")
			}
			for _, r := range o.receipts {
				if r.WriteOutcomeUnknown {
					t.Fatal("read marked uncertain write")
				}
			}
			saveEvidence(t, f, "native-metadata176-"+mode, map[string]any{"original_native_replies": observed, "receipts": o.receipts, "calls": calls.Load(), "no_partial_metadata": true, "fault_injected_after_native_response": true})
		})
	}
}
