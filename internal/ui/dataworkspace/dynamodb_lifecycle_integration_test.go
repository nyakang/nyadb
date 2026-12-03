package dataworkspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/dynamodb"
)

func TestDynamoDBGridNativeCancellationRetirementAndParkedAuxiliary(t *testing.T) {
	original := dynamoGridFixtureFor(t)
	for _, mode := range []string{"page_cancel", "malformed_page", "count_cancel", "field_cancel", "disconnect", "close"} {
		t.Run(mode, func(t *testing.T) {
			var armed atomic.Bool
			var queries atomic.Int32
			reached, release := make(chan struct{}, 1), make(chan struct{})
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, e := io.ReadAll(r.Body)
				if e != nil {
					return
				}
				req, e := http.NewRequestWithContext(context.Background(), "POST", original.Endpoint+"/", bytes.NewReader(raw))
				if e != nil {
					t.Error(e)
					return
				}
				req.Header = r.Header.Clone()
				response, e := http.DefaultClient.Do(req)
				if e != nil {
					t.Error(e)
					return
				}
				defer response.Body.Close()
				body, e := io.ReadAll(response.Body)
				if e != nil {
					t.Error(e)
					return
				}
				target := strings.TrimPrefix(r.Header.Get("X-Amz-Target"), "DynamoDB_20120810.")
				if target == "Query" {
					queries.Add(1)
				}
				selected := target == "Query"
				if mode == "count_cancel" {
					selected = target == "Scan"
				}
				if mode == "field_cancel" {
					selected = target == "GetItem"
				}
				if selected && armed.CompareAndSwap(true, false) {
					reached <- struct{}{}
					if mode == "malformed_page" {
						body = []byte(`{"Items":[],"Count":1}`)
					} else {
						select {
						case <-release:
						case <-r.Context().Done():
						}
						if r.Context().Err() != nil {
							return
						}
					}
				}
				w.Header().Set("Content-Type", "application/x-amz-json-1.0")
				w.WriteHeader(response.StatusCode)
				_, _ = w.Write(body)
			}))
			t.Cleanup(proxy.Close)
			t.Cleanup(func() { close(release) })
			f := original
			f.Endpoint = proxy.URL
			s, h, active := dynamoGridState(t, f)
			d := s.OpenObject(1, h.Namespace("").Object("table", "grid182"), h.Capabilities())
			d.limit = 2
			readDynamoGrid(t, s, d, `{"filter":{"pk":"page182","sk":{"$gte":2}}}`)
			d.selectedRow, d.grid.Cells.Cursor = 0, "document"
			p := s.inspectorPanel(d)
			cached := d.page
			armed.Store(true)
			if mode == "count_cancel" {
				s.inspector.LoadCount(p, nil)
			} else if mode == "field_cancel" {
				s.inspector.LoadChunk(p, nil)
			} else {
				s.Load(ui.Services{}, d, true)
			}
			select {
			case <-reached:
			case <-time.After(40 * time.Second):
				t.Fatal("native response never reached held gateway")
			}
			switch mode {
			case "count_cancel":
				s.inspector.CancelCount(p)
				s.inspector.LoadChunk(p, nil)
				waitDynamoGrid(t, s, func() bool { return !p.ChunkLoading() })
				if p.CountLoading() || p.Count() != nil || p.ChunkError() != "" || p.ChunkText() == "" || d.readRetired {
					t.Fatal("count cancellation affected original field/page")
				}
			case "field_cancel":
				s.inspector.CancelChunk(p)
				s.inspector.LoadCount(p, nil)
				waitDynamoGrid(t, s, func() bool { return !p.CountLoading() })
				if p.ChunkLoading() || p.ChunkText() != "" || p.Count() == nil || *p.Count() != 1007 || d.readRetired {
					t.Fatal("field cancellation affected whole count/page")
				}
			case "close":
				s.Close(d)
				if !d.closed || d.page != nil || d.runtimeLease != nil || d.results != nil || p.chunkLoader != nil {
					t.Fatal("close retains original executors")
				}
			case "disconnect":
				h.Close()
				active.Connected = false
				parkDynamoGrid(t, d)
				s.Consume(ui.Services{})
				if d.loading || d.page != cached || d.err == "" {
					t.Fatal("disconnect delivered late page")
				}
				s.Close(d)
				if d.runtimeLease != nil {
					t.Fatal("disconnect cleanup retained lease")
				}
			default:
				if mode == "page_cancel" {
					s.Cancel(d)
					if !d.loading || !d.readRetired || d.results == nil {
						t.Fatal("cancel settled without consuming executor acknowledgement")
					}
				}
				parkDynamoGrid(t, d)
				// Auxiliary readers still use the original table and item after page retirement.
				s.inspector.LoadCount(p, nil)
				s.inspector.LoadChunk(p, nil)
				active.ProfileID = 999
				var count countResult
				var field chunkResult
				select {
				case count = <-p.info.countResults:
				case <-time.After(40 * time.Second):
					t.Fatal("count stalled")
				}
				select {
				case field = <-p.chunkResults:
				case <-time.After(40 * time.Second):
					t.Fatal("field stalled")
				}
				counts := make(chan countResult, 1)
				counts <- count
				p.info.countResults = counts
				fields := make(chan chunkResult, 1)
				fields <- field
				p.chunkResults = fields
				s.Consume(ui.Services{})
				if !d.loading || !p.CountLoading() || !p.ChunkLoading() || d.page != cached {
					t.Fatal("parked original completions consumed")
				}
				active.ProfileID = 182
				s.Consume(ui.Services{})
				if d.loading || !d.readRetired || d.page != cached || d.err == "" || p.CountError() != "" || p.Count() == nil || *p.Count() != 1007 || p.ChunkError() != "" || p.ChunkText() == "" {
					t.Fatal("original acknowledgement or auxiliary result", d.err, p.CountError(), p.ChunkError())
				}
				before := queries.Load()
				s.Load(ui.Services{}, d, true)
				if d.loading || queries.Load() != before || !s.CanReopen(d) {
					t.Fatal("retired read replayed")
				}
				if mode == "malformed_page" && d.nativeReadFailure.JSON == "" {
					t.Fatal("native failed read receipt lost")
				}
				reopened := 0
				s.deps.ReopenDocument = func(_ ui.Services, original *Document) {
					if original != d || original.Object() != cached.Object || original.Generation() != active.Generation {
						t.Fatal("reopen lost original identity")
					}
					reopened++
					s.Close(original)
					next := s.OpenObject(99, cached.Object, h.Capabilities())
					if next.Busy() || next.Page() != nil || queries.Load() != before {
						t.Fatal("reopen automatically executed")
					}
					next.limit = 2
					readDynamoGrid(t, s, next, `{"filter":{"pk":"page182","sk":{"$gte":2}}}`)
					if next.page == cached || next.readRetired || next.err != "" {
						t.Fatal("fresh original lease did not recover")
					}
				}
				active.ProfileID = 999
				s.Reopen(ui.Services{}, d)
				active.ProfileID = 182
				active.Generation++
				s.Reopen(ui.Services{}, d)
				active.Generation--
				if reopened != 0 {
					t.Fatal("foreign profile/generation reopened")
				}
				s.Reopen(ui.Services{}, d)
				if reopened != 1 {
					t.Fatal("explicit original reopen missing")
				}

			}
			saveDynamoGrid(t, original, "grid182-lifecycle-"+mode, map[string]any{"mode": mode, "real_response_before_fault": true, "query_calls": queries.Load(), "cached_original_preserved": mode != "close", "retired": d.readRetired, "no_replay": true, "private_completions": true})
		})
	}
}

func TestDynamoDBGridRejectsSameNameTableReplacement(t *testing.T) {
	f := dynamoGridFixtureFor(t)
	s, h, _ := dynamoGridState(t, f)
	schema := map[string]any{"TableName": "grid182binary", "BillingMode": "PAY_PER_REQUEST", "KeySchema": []any{map[string]string{"AttributeName": "key", "KeyType": "HASH"}}, "AttributeDefinitions": []any{map[string]string{"AttributeName": "key", "AttributeType": "B"}}}
	adminDynamoGrid(t, f, "CreateTable", schema)
	nativeDynamoGrid(t, f, "PutItem", map[string]any{"TableName": "grid182binary", "Item": map[string]any{"key": map[string]string{"B": "AP+A"}, "_id": map[string]string{"S": "user binary id"}}})
	d := s.OpenObject(7, h.Namespace("").Object("table", "grid182binary"), h.Capabilities())
	readDynamoGrid(t, s, d, `{}`)
	original := d.page
	if !strings.Contains(original.Rows[0][0].Text, `"type":"binary"`) {
		t.Fatal("binary key lost")
	}
	adminDynamoGrid(t, f, "DeleteTable", map[string]string{"TableName": "grid182binary"})
	schema["KeySchema"] = []any{map[string]string{"AttributeName": "replacement", "KeyType": "HASH"}}
	schema["AttributeDefinitions"] = []any{map[string]string{"AttributeName": "replacement", "AttributeType": "S"}}
	adminDynamoGrid(t, f, "CreateTable", schema)
	s.Refresh(ui.Services{}, d)
	waitDynamoGrid(t, s, func() bool { return !d.Busy() })
	if d.page != original || !d.readRetired || d.err == "" || d.nativeReadFailure.JSON == "" {
		t.Fatal("replacement changed original page")
	}
	p := s.inspectorPanel(d)
	s.inspector.LoadCount(p, nil)
	waitDynamoGrid(t, s, func() bool { return !p.CountLoading() })
	if p.CountError() == "" || p.Count() != nil {
		t.Fatal("replacement count accepted")
	}
	s.inspector.LoadFilteredCount(p, nil)
	waitDynamoGrid(t, s, func() bool { return !p.FilteredCountLoading() })
	if p.FilteredCountError() == "" || p.FilteredCount() != nil || p.filtered.failure == "" {
		t.Fatal("replacement filtered count accepted or receipt lost")
	}
	saveDynamoGrid(t, f, "grid182-replacement", map[string]any{"original": original, "failure": json.RawMessage(d.nativeReadFailure.JSON), "real_table_recreated": true, "cached_original_preserved": true, "whole_count_rejected": true, "filtered_count_rejected": true, "filtered_count_failure": p.filtered.failure, "incarnation_guarantee": false})
}

func adminDynamoGrid(t *testing.T, f dynamoGridFixture, operation string, body any) json.RawMessage {
	t.Helper()
	raw, e := json.Marshal(body)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "POST", f.Endpoint+"/", bytes.NewReader(raw))
	if e != nil {
		t.Fatal(e)
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/x-amz-json-1.0")
	req.Header.Set("X-Amz-Target", "DynamoDB_20120810."+operation)
	sum := sha256.Sum256(raw)
	if e = v4.NewSigner().SignHTTP(ctx, aws.Credentials{AccessKeyID: f.AccessKeyID, SecretAccessKey: f.Secret, SessionToken: f.Token}, req, hex.EncodeToString(sum[:]), "dynamodb", "us-east-1", time.Now()); e != nil {
		t.Fatal(e)
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, e := client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer response.Body.Close()
	reply, e := io.ReadAll(io.LimitReader(response.Body, dynamodb.ResponseLimit+1))
	if e != nil || response.StatusCode != 200 || len(reply) > dynamodb.ResponseLimit {
		t.Fatal("owned fixture administration", response.StatusCode, e)
	}
	return reply
}
