package dynamodb

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestDynamoDBNativeDataFaultsRetainOriginalReadEvidence(t *testing.T) {
	f := dataFixture(t)
	for _, mode := range []string{"page_missing_count", "page_bad_item", "page_repeat_key", "count_missing_count", "count_oversized", "count_repeat_key"} {
		t.Run(mode, func(t *testing.T) {
			var queries atomic.Int32
			var mu sync.Mutex
			var replies []json.RawMessage
			var firstKey json.RawMessage
			proxy := httptest.NewServer(forward179(t, f, func(w http.ResponseWriter, r *http.Request, raw []byte, status int, body []byte) bool {
				op := r.Header.Get("X-Amz-Target")
				if !strings.HasSuffix(op, "Query") && !strings.HasSuffix(op, "Scan") {
					return false
				}
				var request map[string]json.RawMessage
				_ = json.Unmarshal(raw, &request)
				isCount := string(request["Select"]) == `"COUNT"`
				if isCount != strings.HasPrefix(mode, "count_") {
					return false
				}
				queries.Add(1)
				mu.Lock()
				defer mu.Unlock()
				replies = append(replies, append(json.RawMessage(nil), body...))
				if status != 200 {
					t.Error("fault preceded real native success")
				}
				var v map[string]json.RawMessage
				_ = json.Unmarshal(body, &v)
				switch mode {
				case "page_missing_count", "count_missing_count":
					delete(v, "Count")
				case "page_bad_item":
					v["Items"] = json.RawMessage(`[{"pk":{"S":"page181"},"sk":{"N":"1"},"bad":{"UNKNOWN":"x"}}]`)
					v["Count"] = json.RawMessage(`1`)
				case "count_oversized":
					v["Count"] = json.RawMessage(`1001`)
				case "page_repeat_key", "count_repeat_key":
					if firstKey == nil {
						firstKey = append(json.RawMessage(nil), v["LastEvaluatedKey"]...)
					}
					v["LastEvaluatedKey"] = firstKey
				}
				w.Header().Set("Content-Type", "application/x-amz-json-1.0")
				_ = json.NewEncoder(w).Encode(v)
				return true
			}))
			defer proxy.Close()
			cfg := config(f)
			cfg.Endpoint = proxy.URL
			s := session179(t, 181, cfg, f.Secret, f.Token)
			l := data181(t, s, f.Table)
			var e error
			if strings.HasPrefix(mode, "count_") {
				var result *contract.DataCount
				result, e = l.count(t.Context(), 181, "us-east-1", f.Table)
				if result != nil {
					t.Fatal("failed count published partial value")
				}
			} else {
				var page *contract.DataPage
				limit := 2
				filter := `{"filter":{"pk":"page181"}}`
				if mode == "page_repeat_key" {
					filter = `{"filter":{"pk":"page181","keep":true}}`
					limit = 1
				}
				page, e = l.page(t.Context(), 181, "us-east-1", f.Table, options181(l, filter, limit))
				if page != nil {
					t.Fatal("failed page published partial rows")
				}
				if _, next := l.page(t.Context(), 181, "us-east-1", f.Table, options181(l, filter, limit)); !errors.Is(next, ErrRetired) {
					t.Fatal("failed page range not retired", next)
				}
			}
			var original *contract.DataReadError
			if !errors.Is(e, ErrProtocol) || !errors.As(e, &original) || original.Object != l.object || original.NativeJSON == "" || queries.Load() > 2 {
				t.Fatal("original read error", e, queries.Load())
			}
			mu.Lock()
			saved := append([]json.RawMessage(nil), replies...)
			mu.Unlock()
			saveEvidence(t, f, "native-data181-fault-"+mode, map[string]any{"original": original, "native_replies": saved, "queries": queries.Load(), "no_partial_result": true, "fault_after_native_reply": true})
		})
	}
}
func TestDynamoDBNativeDataIndependentCancellationAndClose(t *testing.T) {
	f := dataFixture(t)
	for _, mode := range []string{"page_cancel", "count_cancel", "field_cancel", "row_capture", "document_close", "session_close"} {
		t.Run(mode, func(t *testing.T) {
			var armed atomic.Bool
			arrived, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			var requests atomic.Int32
			proxy := httptest.NewServer(forward179(t, f, func(w http.ResponseWriter, r *http.Request, raw []byte, status int, body []byte) bool {
				requests.Add(1)
				var request map[string]json.RawMessage
				_ = json.Unmarshal(raw, &request)
				target := strings.HasSuffix(r.Header.Get("X-Amz-Target"), "Query")
				if mode == "count_cancel" {
					target = string(request["Select"]) == `"COUNT"`
				}
				if mode == "field_cancel" || mode == "row_capture" {
					target = strings.HasSuffix(r.Header.Get("X-Amz-Target"), "GetItem")
				}
				if !target || !armed.CompareAndSwap(true, false) {
					return false
				}
				if status != 200 {
					t.Error("held response was not native success")
				}
				close(arrived)
				<-release
				w.Header().Set("Content-Type", "application/x-amz-json-1.0")
				w.WriteHeader(status)
				_, _ = w.Write(body)
				return true
			}))
			defer proxy.Close()
			defer unblock()
			cfg := config(f)
			cfg.Endpoint = proxy.URL
			s := session179(t, 181, cfg, f.Secret, f.Token)
			l := data181(t, s, f.Table)
			sibling := data181(t, s, f.Table)
			options := options181(l, `{"filter":{"pk":"page181"}}`, 2)
			first := page181(t, l, options)
			ref := *first.RowRefs[0]
			ref.Columns = append([]string(nil), ref.Columns...)
			ref.Values = [][]byte{append([]byte(nil), ref.Values[0]...)}
			ref.TypedValues = append([]contract.Cell(nil), ref.TypedValues...)
			var capturedRow *contract.DataRow
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			armed.Store(true)
			go func() {
				var e error
				switch mode {
				case "row_capture":
					capturedRow, e = l.row(ctx, 181, "us-east-1", f.Table, ref)
				case "count_cancel":
					_, e = l.count(ctx, 181, "us-east-1", f.Table)
				case "field_cancel":
					_, e = l.chunk(ctx, 181, "us-east-1", f.Table, "document", *first.RowRefs[0], 0, 1024)
				default:
					_, e = l.page(ctx, 181, "us-east-1", f.Table, options)
				}
				done <- e
			}()
			await179(t, arrived)
			// A separate read scope completes while the original native reply is parked.
			if mode == "count_cancel" {
				page181(t, l, options)
			} else {
				if count, e := l.count(t.Context(), 181, "us-east-1", f.Table); e != nil || count.Value < 1007 {
					t.Fatal("count shared page/field cancellation scope", e)
				}
			}
			switch mode {
			case "row_capture":
				ref.Columns[0] = "changed"
				ref.Values[0][0] ^= 1
				ref.TypedValues[0].Text = "changed"
				unblock()
			case "document_close":
				if e := l.Close(); e != nil {
					t.Fatal(e)
				}
			case "session_close":
				if e := s.Close(); e != nil {
					t.Fatal(e)
				}
			default:
				cancel()
			}
			e := await179(t, done)
			if mode == "row_capture" {
				if e != nil || capturedRow == nil || !reflect.DeepEqual(capturedRow.PreviewSnapshot, first.RowSnapshots[0]) {
					t.Fatal("row worker captured caller-owned reference after IO", e)
				}
			} else if !errors.Is(e, context.Canceled) {
				t.Fatal("original executor not acknowledged", e)
			}
			unblock()
			if mode == "page_cancel" {
				if _, e = l.page(t.Context(), 181, "us-east-1", f.Table, options); !errors.Is(e, ErrRetired) {
					t.Fatal("page cancellation silently replayed", e)
				}
			}
			if mode == "count_cancel" || mode == "field_cancel" {
				page181(t, l, options)
			}
			if mode != "session_close" {
				page181(t, sibling, options181(sibling, `{"filter":{"pk":"page181"}}`, 2))
			}
			if mode == "session_close" {
				if _, e = s.ReserveDataDocument(l.object); !errors.Is(e, contract.ErrRevoked) {
					t.Fatal("closed session reserved data")
				}
			}
			saveEvidence(t, f, "native-data181-lifecycle-"+mode, map[string]any{"original_executor_acknowledged": true, "independent_read_completed": true, "sibling_usable": mode != "session_close", "fault_after_native_reply": true, "requests": requests.Load()})
		})
	}
}
