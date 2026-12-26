package dataworkspace

import (
	"encoding/json"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dynamodb"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

type dynamoGridFixture struct{ Endpoint, AccessKeyID, Secret, Token, Evidence string }

func dynamoGridFixtureFor(t *testing.T) dynamoGridFixture {
	t.Helper()
	if os.Getenv("NYADB_DYNAMODB_GRID_IT") != "1" {
		t.Skip("owned DynamoDB shared-grid fixture required")
	}
	raw, e := os.ReadFile(os.Getenv("NYADB_DYNAMODB_NATIVE_FIXTURE"))
	if e != nil {
		t.Fatal(e)
	}
	var f dynamoGridFixture
	if json.Unmarshal(raw, &f) != nil || !strings.HasPrefix(f.Endpoint, "http://127.0.0.1:") || f.Evidence == "" {
		t.Fatal("invalid owned fixture")
	}
	return f
}
func (f dynamoGridFixture) config() connections.DynamoDBConfig {
	return connections.DynamoDBConfig{Endpoint: f.Endpoint, Region: "us-east-1", AccessKeyID: f.AccessKeyID, ConnectTimeoutSeconds: 5, RequestTimeoutSeconds: 20}
}
func dynamoGridState(t *testing.T, f dynamoGridFixture) (*State, *dynamodb.Session, *Session) {
	t.Helper()
	handle, e := dynamodb.OpenScopedSession(t.Context(), 182, f.config(), f.Secret, f.Token)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { handle.Close() })
	active := &Session{ProfileID: 182, Generation: 1, Connected: true}
	runtime := contract.ComposeData(handle)
	s := New(Dependencies{Session: func() Session { return *active }, SessionFor: func(id int64) Session {
		return Session{ProfileID: id, Generation: active.Generation, Connected: active.Connected}
	}, RuntimeFor: func(int64) Runtime { return runtime }, ReopenDocument: func(ui.Services, *Document) {}, Inspector: InspectorDependencies{Profile: func(int64) (connections.Profile, bool) { return connections.Profile{Kind: "dynamodb"}, true }, Session: func() Session { return *active }}})
	t.Cleanup(s.CloseAll)
	return s, handle, active
}
func waitDynamoGrid(t *testing.T, s *State, done func() bool) {
	t.Helper()
	until := time.Now().Add(40 * time.Second)
	for !done() && time.Now().Before(until) {
		s.Consume(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	s.Consume(ui.Services{})
	if !done() {
		t.Fatal("original grid request did not settle")
	}
}
func readDynamoGrid(t *testing.T, s *State, d *Document, raw string) {
	t.Helper()
	d.selectorDraft = raw
	s.applyDataSelector(ui.Services{}, d)
	waitDynamoGrid(t, s, func() bool { return !d.Busy() })
	if d.err != "" || d.selectorError != "" || d.page == nil {
		t.Fatal("native grid read", d.err, d.selectorError)
	}
}
func saveDynamoGrid(t *testing.T, f dynamoGridFixture, name string, v any) {
	t.Helper()
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.Evidence, name+".json"), b, 0600); e != nil {
		t.Fatal(e)
	}
}
func nativeDynamoGrid(t *testing.T, f dynamoGridFixture, op string, body any) dynamodb.Receipt {
	t.Helper()
	c, e := dynamodb.Open(t.Context(), f.config(), f.Secret, f.Token)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	raw, _ := json.Marshal(body)
	r, e := c.Do(t.Context(), dynamodb.Request{Operation: op, Body: raw})
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func parkDynamoGrid(t *testing.T, d *Document) {
	t.Helper()
	select {
	case r := <-d.results:
		out := make(chan mysqlDataResult, 1)
		out <- r
		d.results = out
	case <-time.After(40 * time.Second):
		t.Fatal("original page did not finish")
	}
}

func TestDynamoDBGridOriginalPagingSelectorsAndInspector(t *testing.T) {
	f := dynamoGridFixtureFor(t)
	s, h, active := dynamoGridState(t, f)
	object := h.Namespace("").Object("table", "grid182")
	a, b := s.OpenObject(1, object, h.Capabilities()), s.OpenObject(2, object, h.Capabilities())
	a.limit, b.limit = 2, 2
	a.sortColumn = "document"
	a.sortDescending = true
	a.sortRules = []contract.DataSortRule{{Column: "document", Descending: true}}
	a.sortDraft = []mysqlDataSortDraft{{Column: "key"}}
	a.sort = ui.SortOrder{Column: "key"}
	a.selectorHistory = true
	a.selectorHistorySorts = []contract.DataSortRule{{Column: "key", Descending: true}}
	const selection = `{"filter":{"pk":"page182"},"sort":{"sk":1}}`
	readDynamoGrid(t, s, a, selection)
	if a.sortColumn != "" || len(a.sortRules) != 0 || len(a.sortDraft) != 0 || a.sort.Column != "" || a.selectorHistory || a.selectorHistorySorts != nil {
		t.Fatal("SQL sorting survived native selector")
	}
	if len(a.page.Rows) != 2 || !a.page.Rows[0][1].Truncated || len([]rune(a.page.Rows[0][1].Text)) != 1024 || a.page.StableOrder || !a.page.LiveRead || a.page.NextCursor == nil {
		t.Fatal("original bounded page")
	}
	if !a.editable() || !a.capabilities.EditableTables || a.capabilities.Import || a.capabilities.Export || len(s.filterColumns(a, a.page.Columns)) != 0 {
		t.Fatal("complete DynamoDB base table did not expose only supported tools")
	}
	for _, c := range a.columns {
		if c.Sortable {
			t.Fatal("unsupported SQL sort")
		}
	}
	first := a.page
	s.changeMySQLDataPage(ui.Services{}, a, 2)
	waitDynamoGrid(t, s, func() bool { return !a.Busy() })
	if a.err != "" || len(a.page.Rows) != 2 || !strings.Contains(a.page.Rows[0][0].Text, `"sk":3`) {
		t.Fatal("next original cursor", a.err)
	}
	s.changeMySQLDataPage(ui.Services{}, a, 0)
	waitDynamoGrid(t, s, func() bool { return !a.Busy() })
	if a.err != "" || !reflect.DeepEqual(a.page.Rows, first.Rows) {
		t.Fatal("back cursor", a.err)
	}
	cached, request := a.page, a.request
	a.pageNumberDraft = "99"
	if s.jumpDataPage(ui.Services{}, a) || a.page != cached || a.request != request {
		t.Fatal("unseen jump dispatched")
	}
	a.selectorDraft = `{"filter":[]}`
	s.applyDataSelector(ui.Services{}, a)
	if a.selectorError == "" || a.page != cached || a.request != request {
		t.Fatal("invalid selector dispatched")
	}
	oldCursor := first.NextCursor
	readDynamoGrid(t, s, a, `{"filter":{"pk":"page182","keep":true}}`)
	if len(a.page.Rows) != 1 || len(a.cursorHistory) > 1 || a.offset != 0 || !strings.Contains(a.page.Rows[0][0].Text, `"sk":4`) {
		t.Fatal("filter reset or sparse traversal")
	}
	_, e := s.runtimeFor(a).AdvancedLoader(t.Context(), 182, object.Catalog, object.Name, contract.DataOptions{Object: object, Limit: 2, Offset: 2, After: oldCursor, FilterColumn: "_dynamodb_request", FilterMode: "dynamodb_native", FilterValue: selection})
	if e == nil {
		t.Fatal("old cursor range survived filter reset")
	}
	readDynamoGrid(t, s, a, selection)
	full, e := s.runtimeFor(a).RowReader(t.Context(), 182, object.Catalog, object.Name, *a.page.RowRefs[0])
	if e != nil || !dataCompleteRowMatches(a.page.RowSnapshots[0], full) || !strings.Contains(full.Values["document"].Text, "12345678901234567890.123456789012345678") || !strings.Contains(full.Values["document"].Text, `"_id":"user real id"`) {
		t.Fatal("complete original typed row", e)
	}
	a.selectedRow, a.grid.Cells.Cursor = 0, "document"
	panel := s.inspectorPanel(a)
	s.inspector.LoadInfo(panel, nil, false)
	s.inspector.LoadCount(panel, nil)
	s.inspector.LoadChunk(panel, nil)
	waitDynamoGrid(t, s, func() bool { return !panel.InfoLoading() && !panel.CountLoading() && !panel.ChunkLoading() })
	if panel.Info() == nil || panel.Info().Engine != "DynamoDB" || panel.Count() == nil || *panel.Count() != 1007 || panel.ChunkNext() != 1024 || panel.ChunkError() != "" || panel.CountError() != "" {
		t.Fatal("independent inspector", panel.InfoError(), panel.CountError(), panel.ChunkError())
	}
	chunks := panel.ChunkText()
	for !panel.chunkDone {
		s.inspector.LoadChunk(panel, nil)
		waitDynamoGrid(t, s, func() bool { return !panel.ChunkLoading() })
		if panel.ChunkError() != "" {
			t.Fatal(panel.ChunkError())
		}
		chunks += panel.ChunkText()
	}
	if chunks != full.Values["document"].Text {
		t.Fatal("bounded chunks lost original complete document")
	}
	// Restoration preserves the native request, but does not execute it.
	entry := a.tools.history[0]
	cached, request = a.page, a.request
	s.restoreDataHistory(a, entry)
	if a.page != cached || a.request != request || a.loading || a.selectorDraft != selection {
		t.Fatal("history replayed read")
	}
	original := a.page.NativeReadJSON
	defer i18n.SetLocaleFunc(nil)
	for _, language := range []string{"en", "zh-Hans"} {
		i18n.SetLocaleFunc(func() string { return language })
		for _, width := range []int{1280, 720} {
			for _, view := range []string{"grid", "receipt"} {
				a.nativeReadReceipt.JSON, a.nativeReadReceipt.Open = original, view == "receipt"
				a.selectorOpen = true
				tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, a); s.Modals(c) }, width, 800)
				tt.SetLocale(language)
				tt.Frame()
				if view == "grid" && (!tt.HasText(locales.Text("应用 DynamoDB 读取")) || strings.Contains(mysqlDataQueryStatus(a), "SQL")) {
					t.Fatal("native selector or query label")
				}
				if view == "receipt" {
					if e := tt.Click(locales.Text("复制完整回执")); e != nil || tt.Clipboard() != original {
						t.Fatal("full receipt clipboard", e)
					}
				}
				file, e := os.Create(filepath.Join(f.Evidence, "grid182-"+language+"-"+view+"-"+stringWidth(width)+".png"))
				if e != nil {
					t.Fatal(e)
				}
				e = png.Encode(file, tt.Image())
				file.Close()
				if e != nil {
					t.Fatal(e)
				}
			}
		}
	}
	a.nativeReadReceipt.Open = false
	path := filepath.Join(f.Evidence, "grid182-export.json")
	s.exportDataNativeEvidence(ui.Services{}, a, &a.nativeReadReceipt, func(mygo.SaveDialogOptions) (string, error) { return path, nil }, "导出完整回执", "read.json")
	waitDynamoGrid(t, s, func() bool { return a.nativeReadReceipt.Results == nil })
	raw, e := os.ReadFile(path)
	if e != nil || string(raw) != original {
		t.Fatal("complete export", e)
	}
	readDynamoGrid(t, s, b, selection)
	s.Load(ui.Services{}, a, true)
	active.ProfileID = 999
	parkDynamoGrid(t, a)
	cached = a.page
	s.Consume(ui.Services{})
	if !a.loading || a.page != cached {
		t.Fatal("parked completion consumed")
	}
	active.ProfileID = 182
	s.Consume(ui.Services{})
	if a.loading || a.err != "" {
		t.Fatal("original activation")
	}
	s.Load(ui.Services{}, b, true)
	parkDynamoGrid(t, b)
	cached = b.page
	active.Generation++
	s.Consume(ui.Services{})
	if b.loading || b.page != cached || b.err == "" {
		t.Fatal("stale generation replaced cache")
	}
	active.Generation--
	// The original full row is invalid after an independently acknowledged mutation.
	changed := nativeDynamoGrid(t, f, "UpdateItem", map[string]any{"TableName": "grid182", "Key": map[string]any{"pk": map[string]string{"S": "page182"}, "sk": map[string]string{"N": "1"}}, "UpdateExpression": "SET payload=:v", "ExpressionAttributeValues": map[string]any{":v": map[string]string{"S": "changed through independent client"}}})
	_, e = s.runtimeFor(a).RowReader(t.Context(), 182, object.Catalog, object.Name, *a.page.RowRefs[0])
	if !errors.Is(e, contract.ErrDataConflict) {
		t.Fatal("changed original accepted", e)
	}
	countObservation := panel.info.countObservation
	s.Close(a)
	if a.page != nil || a.runtimeLease != nil || panel.chunkLoader != nil {
		t.Fatal("close retains resources")
	}
	saveDynamoGrid(t, f, "grid182-reading", map[string]any{"object": object, "original": first, "full": full, "whole_count": countObservation, "mutation": changed, "shared_grid": true, "native_desktop": false, "typed_full_row": true, "bounded_chunks_exact": true, "cursor_back_and_reset": true, "history_no_replay": true, "parked_original_activation": true, "generation_preserves_cache": true, "changed_original_rejected": true, "receipt_clipboard_export": true, "close_releases_resources": true})
}
func stringWidth(n int) string {
	if n == 1280 {
		return "1280"
	}
	return "720"
}

func TestDynamoDBGridIndexProjectionsStayReadOnly(t *testing.T) {
	f := dynamoGridFixtureFor(t)
	s, h, _ := dynamoGridState(t, f)
	observed := map[string]any{}
	for i, tc := range []struct {
		name, raw string
		partial   bool
	}{
		{"global_all", `{"filter":{"$index":"by_group","gpk":"page182"},"sort":{"sk":-1}}`, false},
		{"global_keys", `{"filter":{"$index":"only_keys","gpk":"page182"}}`, true},
		{"local_include", `{"filter":{"$index":"by_rank","pk":"page182"},"sort":{"rank":1}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := s.OpenObject(uint64(10+i), h.Namespace("").Object("table", "grid182"), h.Capabilities())
			d.limit = 2
			readDynamoGrid(t, s, d, tc.raw)
			if len(d.page.Rows) != 2 || d.editable() == tc.partial || (d.page.ReadWarning != "") != tc.partial {
				t.Fatal("projection permissions")
			}
			full, e := s.runtimeFor(d).RowReader(t.Context(), 182, "us-east-1", "grid182", *d.page.RowRefs[0])
			if e != nil || !strings.Contains(full.Values["document"].Text, "amount") {
				t.Fatal("explicit base-item read", e)
			}
			if !reflect.DeepEqual(full.PreviewSnapshot, d.page.RowSnapshots[0]) || dataCompleteRowMatches(d.page.RowSnapshots[0], full) == tc.partial {
				t.Fatal("partial row silently promoted")
			}
			d.selectedRow, d.grid.Cells.Cursor = 0, "document"
			p := s.inspectorPanel(d)
			s.inspector.LoadChunk(p, nil)
			waitDynamoGrid(t, s, func() bool { return !p.ChunkLoading() })
			if p.ChunkError() != "" || p.ChunkText() == "" {
				t.Fatal("explicit base-item field", p.ChunkError())
			}
			observed[tc.name] = map[string]any{"page": d.page, "full": full, "explicit_field": p.ChunkText(), "partial": tc.partial, "no_write_grant": tc.partial}
			s.Close(d)
		})
	}
	saveDynamoGrid(t, f, "grid182-projections", observed)
}
