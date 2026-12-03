package dataworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestDynamoDBGridFilteredCountCapturedScopeAndNativeTraversal(t *testing.T) {
	f := dynamoGridFixtureFor(t)
	s, h, active := dynamoGridState(t, f)
	d := s.OpenObject(183, h.Namespace("").Object("table", "grid182"), h.Capabilities())
	d.limit = 2
	cases := []struct {
		name, selector, operation, index string
		count                            int64
	}{
		{"query", `{"filter":{"pk":"page182"},"sort":{"sk":1}}`, "Query", "", 4},
		{"query_sparse", `{"filter":{"pk":"count182","sk":{"$gte":1001}}}`, "Query", "", 2},
		{"scan_sparse", `{"filter":{"keep":true}}`, "Scan", "", 1},
		{"gsi_all", `{"filter":{"$index":"by_group","gpk":"page182","keep":true}}`, "Query", "by_group", 1},
		{"gsi_keys", `{"filter":{"$index":"only_keys","gpk":"page182"}}`, "Query", "only_keys", 4},
		{"lsi_include", `{"filter":{"$index":"by_rank","pk":"page182","rank":{"$gte":2}}}`, "Query", "by_rank", 3},
		{"empty", `{"filter":{"pk":"absent"}}`, "Query", "", 0},
		{"multi_page_query", `{"filter":{"pk":"count182"}}`, "Query", "", 1003},
		{"whole_scan", `{}`, "Scan", "", 1007},
	}
	evidence := map[string]any{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			readDynamoGrid(t, s, d, tc.selector)
			p := s.inspectorPanel(d)
			s.inspector.LoadFilteredCount(p, nil)
			waitDynamoGrid(t, s, func() bool { return !p.FilteredCountLoading() })
			got := p.FilteredCount()
			if p.FilteredCountError() != "" || got == nil || got.Count.Value != tc.count || !p.FilteredCountCurrent() {
				t.Fatal("original filtered count", got, p.FilteredCountError())
			}
			var native struct {
				Requests []struct {
					Request struct {
						Operation string
						Body      json.RawMessage
					}
					Body []byte
				}
			}
			if json.Unmarshal([]byte(got.Count.NativeJSON), &native) != nil {
				t.Fatal("missing complete count receipt")
			}
			var total int64
			pages := 0
			for _, r := range native.Requests {
				if r.Request.Operation == tc.operation {
					var request struct{ Select, IndexName string }
					var response struct{ Count int64 }
					if json.Unmarshal(r.Request.Body, &request) != nil || request.Select != "COUNT" || request.IndexName != tc.index || json.Unmarshal(r.Body, &response) != nil {
						t.Fatal("wrong native operation scope")
					}
					total += response.Count
					pages++
				}
			}
			if total != tc.count || pages == 0 || (tc.name == "multi_page_query" || tc.name == "whole_scan" || tc.name == "scan_sparse") && pages < 2 {
				t.Fatal("count failed to traverse all native boundaries", total, pages)
			}
			// The selector draft is not an accepted page and must not change its count.
			d.selectorDraft = `{"filter":{"pk":"unapplied"}}`
			if !p.FilteredCountCurrent() {
				t.Fatal("draft relabeled accepted scope")
			}
			evidence[tc.name] = got
		})
	}
	readDynamoGrid(t, s, d, `{"filter":{"pk":"page182"},"sort":{"sk":1}}`)
	p := s.inspectorPanel(d)
	s.inspector.LoadFilteredCount(p, nil)
	waitDynamoGrid(t, s, func() bool { return !p.FilteredCountLoading() })
	original := p.FilteredCount()
	readDynamoGrid(t, s, d, `{"sort":{"sk":-1},"filter":{"pk":"page182"}}`)
	if !p.FilteredCountCurrent() {
		t.Fatal("sort changed count identity")
	}
	readDynamoGrid(t, s, d, `{"filter":{"pk":"page182","keep":true}}`)
	if p.FilteredCountCurrent() || !reflect.DeepEqual(original, p.FilteredCount()) {
		t.Fatal("new filter overwrote previous count")
	}
	s.inspector.LoadCount(p, nil)
	waitDynamoGrid(t, s, func() bool { return !p.CountLoading() })
	if p.Count() == nil || *p.Count() != 1007 || p.CountError() != "" {
		t.Fatal("whole-table count acquired filtered scope")
	}
	s.inspector.LoadFilteredCount(p, nil)
	// Consume only on the original active profile, even after native completion.
	var result filteredCountResult
	select {
	case result = <-p.filtered.results:
	case <-time.After(40 * time.Second):
		t.Fatal("count stalled")
	}
	results := make(chan filteredCountResult, 1)
	results <- result
	p.filtered.results = results
	active.ProfileID = 999
	s.Consume(ui.Services{})
	if !p.FilteredCountLoading() || !reflect.DeepEqual(original, p.FilteredCount()) {
		t.Fatal("parked count consumed")
	}
	active.ProfileID = 182
	s.Consume(ui.Services{})
	if p.FilteredCountLoading() || !p.FilteredCountCurrent() || p.FilteredCount().Count.Value != 1 {
		t.Fatal("original count not delivered")
	}
	saved := p.FilteredCount()
	saved.Request.FilterValue = "mutated"
	if p.FilteredCount().Request.FilterValue == "mutated" {
		t.Fatal("public observation aliases state")
	}
	verifyDynamoCountReceiptUI(t, f, s, d, p, false)
	evidence["scope_lifecycle"] = map[string]any{"sort_independent": true, "draft_independent": true, "old_filter_retained": true, "whole_count": p.Count(), "parked_original": p.FilteredCount()}
	saveDynamoGrid(t, f, "grid183-count-traversal", evidence)
}

func TestDynamoDBGridFilteredCountOriginalCompletionAndFailures(t *testing.T) {
	original := dynamoGridFixtureFor(t)
	for _, mode := range []string{"changed_filter", "generation", "cancel", "disconnect", "close", "missing_count", "truncated", "repeated_boundary", "wrong_count", "wrong_scope"} {
		t.Run(mode, func(t *testing.T) {
			var armed atomic.Bool
			var faultCalls atomic.Int32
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
				resp, e := http.DefaultClient.Do(req)
				if e != nil {
					t.Error(e)
					return
				}
				defer resp.Body.Close()
				body, e := io.ReadAll(resp.Body)
				if e != nil {
					t.Error(e)
					return
				}
				var request struct{ Select string }
				_ = json.Unmarshal(raw, &request)
				if request.Select == "COUNT" && armed.Load() {
					calls := faultCalls.Add(1)
					if calls == 1 {
						reached <- struct{}{}
					}
					switch mode {
					case "missing_count":
						body = []byte(`{"ScannedCount":4}`)
					case "truncated":
						body = []byte(`{"Count":`)
					case "wrong_count":
						body = []byte(`{"Count":5,"ScannedCount":4}`)
					case "repeated_boundary":
						body = []byte(`{"Count":1,"ScannedCount":1,"LastEvaluatedKey":{"pk":{"S":"page182"},"sk":{"N":"2"}}}`)
					default:
						select {
						case <-release:
						case <-r.Context().Done():
							return
						}
					}
				}
				w.Header().Set("Content-Type", "application/x-amz-json-1.0")
				w.WriteHeader(resp.StatusCode)
				_, _ = w.Write(body)
			}))
			t.Cleanup(proxy.Close)
			t.Cleanup(func() { close(release) })
			f := original
			f.Endpoint = proxy.URL
			s, h, active := dynamoGridState(t, f)
			d := s.OpenObject(183, h.Namespace("").Object("table", "grid182"), h.Capabilities())
			d.limit = 2
			readDynamoGrid(t, s, d, `{"filter":{"pk":"page182","sk":{"$gte":2}}}`)
			d.selectedRow, d.grid.Cells.Cursor = 0, "document"
			p := s.inspectorPanel(d)
			s.inspector.LoadFilteredCount(p, nil)
			waitDynamoGrid(t, s, func() bool { return !p.FilteredCountLoading() })
			previous := p.FilteredCount()
			if previous == nil || previous.Count.Value != 3 {
				t.Fatal("initial count", p.FilteredCountError())
			}
			armed.Store(true)
			s.inspector.LoadFilteredCount(p, nil)
			select {
			case <-reached:
			case <-time.After(40 * time.Second):
				t.Fatal("no original native count")
			}
			if mode == "cancel" {
				s.inspector.CancelFilteredCount(p)
				if !p.FilteredCountLoading() || !p.filtered.stopping {
					t.Fatal("cancellation bypassed executor acknowledgement")
				}
			}
			if mode == "generation" {
				active.Generation++
			}
			if mode == "disconnect" {
				active.Connected = false
			}
			if mode == "close" {
				s.Close(d)
			}
			if mode == "changed_filter" {
				readDynamoGrid(t, s, d, `{"filter":{"pk":"page182","keep":true}}`)
			}
			if mode == "changed_filter" || mode == "generation" || mode == "disconnect" || mode == "wrong_scope" {
				release <- struct{}{}
			}
			if mode == "wrong_scope" {
				var result filteredCountResult
				select {
				case result = <-p.filtered.results:
				case <-time.After(40 * time.Second):
					t.Fatal("scope result stalled")
				}
				result.observation.Request.FilterValue = `{}`
				out := make(chan filteredCountResult, 1)
				out <- result
				p.filtered.results = out
			}
			if mode != "close" {
				waitDynamoGrid(t, s, func() bool { return !p.FilteredCountLoading() })
			}
			switch mode {
			case "changed_filter":
				if p.FilteredCountError() != "" || p.FilteredCountCurrent() || !reflect.DeepEqual(previous, p.FilteredCount()) {
					t.Fatal("late count relabeled", p.FilteredCountError())
				}
			case "close":
				if p.filtered.results != nil || p.countSelection != nil || p.FilteredCount() != nil {
					t.Fatal("closed count retained resources")
				}
			default:
				if p.FilteredCountError() == "" || !reflect.DeepEqual(previous, p.FilteredCount()) {
					t.Fatal("failure published a partial or foreign count", p.FilteredCountError())
				}
			}
			if mode == "cancel" {
				armed.Store(false)
				s.inspector.LoadCount(p, nil)
				s.inspector.LoadChunk(p, nil)
				waitDynamoGrid(t, s, func() bool { return !p.CountLoading() && !p.ChunkLoading() })
				if p.CountError() != "" || p.Count() == nil || *p.Count() != 1007 || p.ChunkError() != "" || p.ChunkText() == "" || d.readRetired {
					t.Fatal("filtered count canceled unrelated readers")
				}
			}
			if strings.Contains(mode, "count") || mode == "truncated" || mode == "repeated_boundary" {
				if p.filtered.failure == "" || !strings.Contains(p.filtered.failure, "page182") {
					t.Fatal("failure lost captured filter receipt")
				}
				if mode == "repeated_boundary" && faultCalls.Load() != 2 {
					t.Fatal("repeated boundary was replayed", faultCalls.Load())
				}
			}
			if mode == "missing_count" {
				verifyDynamoCountReceiptUI(t, original, s, d, p, true)
			}
			saveDynamoGrid(t, original, "grid183-count-"+mode, map[string]any{"mode": mode, "native_response_before_fault": true, "calls": faultCalls.Load(), "previous": previous, "retained": p.FilteredCount(), "error": p.FilteredCountError(), "failed_receipt": p.filtered.failure, "no_automatic_replay": true})
		})
	}
}

func verifyDynamoCountReceiptUI(t *testing.T, f dynamoGridFixture, s *State, d *Document, p *Panel, failed bool) {
	t.Helper()
	label := "原筛选计数回执"
	name := "success"
	rawBytes, _ := json.Marshal(p.FilteredCount())
	raw := string(rawBytes)
	if failed {
		label = "原筛选计数失败回执"
		name = "failure"
		raw = p.filtered.failure
	}
	defer i18n.SetLocaleFunc(nil)
	for _, language := range []string{"en", "zh-Hans"} {
		i18n.SetLocaleFunc(func() string { return language })
		for _, width := range []int{900, 720} {
			tt := ui.NewTester(func(c *ui.Context) {
				theme.Apply(c)
				s.Consume(c.Services())
				ui.Column(c).Fill().Children(func() { s.inspector.filteredCountView(c, p) })
				s.Modals(c)
			}, width, 800)
			tt.SetLocale(language)
			tt.Frame()
			if e := tt.Click(locales.Text(label)); e != nil {
				t.Fatal("count receipt action", e)
			}
			tt.Frame()
			if e := tt.Click(locales.Text("复制完整回执")); e != nil || tt.Clipboard() != raw {
				t.Fatal("count clipboard lost original complete scope", e)
			}
			file, e := os.Create(filepath.Join(f.Evidence, "grid183-count-"+name+"-"+language+"-"+strconv.Itoa(width)+".png"))
			if e != nil {
				t.Fatal(e)
			}
			e = png.Encode(file, tt.Image())
			file.Close()
			if e != nil {
				t.Fatal(e)
			}
			if e = tt.Click(locales.Text("关闭")); e != nil {
				t.Fatal(e)
			}
		}
	}
	export := filepath.Join(f.Evidence, "grid183-count-"+name+"-export.json")
	s.exportDataNativeEvidence(ui.Services{}, d, &p.filtered.evidence, func(mygo.SaveDialogOptions) (string, error) { return export, nil }, "导出完整回执", "filtered-count.json")
	waitDynamoGrid(t, s, func() bool { return p.filtered.evidence.Results == nil })
	contents, e := os.ReadFile(export)
	if e != nil || string(contents) != raw {
		t.Fatal("count export lost original complete scope", e)
	}
}
