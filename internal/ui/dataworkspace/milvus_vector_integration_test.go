package dataworkspace

import (
	"context"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/milvus"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestMilvusVectorSharedGridSearchAndOriginalRows(t *testing.T) {
	if os.Getenv("NYADB_MILVUS_VECTOR_IT") != "1" {
		t.Skip("owned native vector fixture required")
	}
	raw, e := os.ReadFile(os.Getenv("NYADB_MILVUS_DEPLOYMENT_FIXTURE"))
	if e != nil {
		t.Fatal(e)
	}
	var f struct {
		Password, CA, Evidence string
		Targets                []struct{ Endpoint string }
	}
	if json.Unmarshal(raw, &f) != nil || len(f.Targets) == 0 {
		t.Fatal("fixture")
	}
	cfg := connections.MilvusConfig{Endpoint: f.Targets[0].Endpoint, Username: "root", Database: "default", TLSMode: "verify-full", CAFile: f.CA, ServerName: "milvus.fixture", RequestTimeoutSeconds: 10}
	ctx := context.Background()
	var admin *milvus.Client
	until := time.Now().Add(120 * time.Second)
	for {
		admin, e = milvus.Open(ctx, cfg, f.Password)
		if e == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal(e)
		}
		time.Sleep(100 * time.Millisecond)
	}
	defer admin.Close()
	run := func(op string, body any) {
		t.Helper()
		raw, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = admin.Do(ctx, milvus.Request{Method: "POST", Path: "/v2/vectordb/" + op, Body: raw}); e != nil {
			t.Fatal("native fixture", e)
		}
	}
	run("databases/create", map[string]any{"dbName": "searchui167"})
	run("collections/create", map[string]any{"dbName": "searchui167", "collectionName": "vectors", "dimension": 2, "metricType": "COSINE", "idType": "Int64", "autoID": false, "params": map[string]any{"consistencyLevel": "Strong"}})
	run("entities/insert", map[string]any{"dbName": "searchui167", "collectionName": "vectors", "data": []any{map[string]any{"id": json.Number("9007199254740993"), "vector": []int{1, 0}, "distance": 12345, "title": "closest; 猫\nnext"}, map[string]any{"id": 2, "vector": []int{0, 1}, "distance": 23456, "title": "second"}, map[string]any{"id": 3, "vector": []int{-1, 0}, "distance": 34567, "title": "third"}}})
	handle, e := milvus.OpenScopedSession(ctx, 167, cfg, f.Password)
	if e != nil {
		t.Fatal(e)
	}
	defer handle.Close()
	object := handle.Namespace("searchui167").Object("table", "vectors")
	active := Session{ProfileID: 167, Generation: 1, Connected: true}
	runtime := contract.ComposeData(handle)
	s := New(Dependencies{Session: func() Session { return active }, SessionFor: func(id int64) Session { return Session{ProfileID: id, Generation: active.Generation, Connected: true} }, RuntimeFor: func(int64) Runtime { return runtime }, Inspector: InspectorDependencies{Session: func() Session { return active }}})
	defer s.CloseAll()
	d := s.OpenObject(1, object, handle.Capabilities())
	d.limit = 1
	wait := func() {
		t.Helper()
		until := time.Now().Add(30 * time.Second)
		for d.Busy() && time.Now().Before(until) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		if d.Busy() || d.err != "" {
			t.Fatal("native vector grid", d.err)
		}
	}
	s.Load(ui.Services{}, d, false)
	wait()
	i18n.SetLocaleFunc(func() string { return "en" })
	defer i18n.SetLocaleFunc(nil)
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, d); s.Modals(c) }, 1280, 800)
	tt.SetLocale("en")
	tt.Frame()
	if e = clickDataToolbar(tt, locales.Text("Milvus 搜索")); e != nil {
		t.Fatal(e)
	}
	input := func(raw string) {
		t.Helper()
		if e := tt.Click(locales.Text("Milvus 原生读取 JSON")); e != nil {
			t.Fatal(e)
		}
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Type(raw)
		tt.Frame()
	}
	cached, request := d.page, d.request
	input(`{"data":[[1,0]],"limit":1,"limit":2}`)
	if e = tt.Click(locales.Text("应用 Milvus 读取")); e != nil {
		t.Fatal(e)
	}
	if d.selectorError == "" || d.page != cached || d.request != request || d.loading {
		t.Fatal("invalid selection executed")
	}
	const selection = `{"data":[[1,0]],"annsField":"vector","limit":2}`
	input(selection)
	if e = tt.Click(locales.Text("应用 Milvus 读取")); e != nil {
		t.Fatal(e)
	}
	wait()
	key, score := slices.Index(d.page.Columns, "id"), slices.Index(d.page.Columns, "distance")
	if len(d.page.Rows) != 1 || d.page.Rows[0][key].Text != "9007199254740993" || d.page.Rows[0][score].Text != "1" || len(d.page.RowRefs) != 0 || len(d.page.RowSnapshots) != 0 || !d.page.HasMore {
		t.Fatal("search rows became original entities")
	}
	searchPage := d.page
	original := d.page.NativeReadJSON
	d.selectedRow, d.grid.Cells.Cursor = 0, "distance"
	if mysqlDataCanEdit(d, 0, score) {
		t.Fatal("search score editable")
	}
	s.changeMySQLDataPage(ui.Services{}, d, 1)
	wait()
	if d.page.Rows[0][key].Text != "2" || d.page.HasMore {
		t.Fatal("native search repeated first page")
	}
	d.selectorDraft = selection
	s.applyDataSelector(ui.Services{}, d)
	wait()
	for _, language := range []string{"en", "zh-Hans"} {
		i18n.SetLocaleFunc(func() string { return language })
		for _, size := range [][2]int{{1280, 800}, {720, 520}} {
			for _, view := range []string{"search", "selector", "receipt"} {
				d.selectorOpen = view == "selector"
				d.nativeReadReceipt.JSON = original
				d.nativeReadReceipt.Open = view == "receipt"
				frame := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, d); s.Modals(c) }, size[0], size[1])
				frame.SetLocale(language)
				frame.Frame()
				if view != "receipt" && !frame.HasText(locales.Text(d.page.ReadNotice)) {
					t.Fatal("search scope hidden", language)
				}
				if view == "selector" {
					for _, label := range []string{"Milvus 原生读取 JSON", "应用 Milvus 读取", "清除 Milvus 读取"} {
						bounds, ok := frame.Find(locales.Text(label))
						if !ok || bounds.X < 0 || bounds.X+bounds.W > float32(size[0])+1 || bounds.Y+bounds.H > float32(size[1])+1 {
							t.Fatal("selector clipped", language, label, bounds)
						}
					}
				}
				if view == "receipt" {
					if e = frame.Click(locales.Text("复制完整回执")); e != nil || frame.Clipboard() != original {
						t.Fatal("original search receipt clipboard", e)
					}
				}
				path := filepath.Join(f.Evidence, "vector167-"+language+"-"+strconv.Itoa(size[0])+"-"+view+".png")
				file, e := os.Create(path)
				if e != nil {
					t.Fatal(e)
				}
				e = png.Encode(file, frame.Image())
				file.Close()
				if e != nil {
					t.Fatal(e)
				}
			}
		}
	}
	d.nativeReadReceipt.Open = false
	d.selectorOpen = false
	path := filepath.Join(f.Evidence, "vector167-ui-search-receipt.json")
	s.exportDataNativeEvidence(ui.Services{}, d, &d.nativeReadReceipt, func(mygo.SaveDialogOptions) (string, error) { return path, nil }, "导出完整回执", "read.json")
	until = time.Now().Add(30 * time.Second)
	for d.nativeReadReceipt.Results != nil && time.Now().Before(until) {
		s.Consume(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	raw, e = os.ReadFile(path)
	if e != nil || string(raw) != original {
		t.Fatal("search receipt export", e)
	}
	savedRequest := d.request
	s.restoreDataHistory(d, d.tools.history[0])
	if d.loading || d.request != savedRequest {
		t.Fatal("history replayed native request")
	}
	d.selectorDraft = `{"filter":"id == 9007199254740993"}`
	s.applyDataSelector(ui.Services{}, d)
	wait()
	distance := slices.Index(d.page.Columns, "distance")
	if len(d.page.RowRefs) != 1 || d.page.Rows[0][distance].Text != "12345" || d.nativeReadReceipt.JSON != original {
		t.Fatal("browse reused search score or overwrote receipt")
	}
	full, e := s.runtimeFor(d).RowReader(ctx, 167, "searchui167", "vectors", *d.page.RowRefs[0])
	if e != nil || !dataCompleteRowMatches(d.page.RowSnapshots[0], full) || full.Values["distance"].Text != "12345" {
		t.Fatal("native original entity", e)
	}
	bad := s.OpenObject(2, object, handle.Capabilities())
	bad.limit = 1
	bad.selectorDraft = `{"data":[[1,0]],"filter":"native invalid syntax !@","limit":1}`
	s.applyDataSelector(ui.Services{}, bad)
	until = time.Now().Add(30 * time.Second)
	for bad.Busy() && time.Now().Before(until) {
		s.Consume(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	if bad.Busy() || !bad.readRetired || bad.err == "" || bad.nativeReadFailure.JSON == "" {
		t.Fatal("original native failure not retained")
	}
	failure := bad.nativeReadFailure.JSON
	if d.nativeReadReceipt.JSON != original {
		t.Fatal("failed read overwrote successful search receipt")
	}
	for _, language := range []string{"en", "zh-Hans"} {
		i18n.SetLocaleFunc(func() string { return language })
		for _, width := range []int{1280, 720} {
			height := 800
			if width == 720 {
				height = 520
			}
			bad.nativeReadFailure.Open = true
			frame := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, bad); s.Modals(c) }, width, height)
			frame.SetLocale(language)
			frame.Frame()
			if !frame.HasText(locales.Text("原始读取失败回执")) {
				t.Fatal("failed receipt label hidden")
			}
			if e := frame.Click(locales.Text("复制完整回执")); e != nil || frame.Clipboard() != failure {
				t.Fatal("failed receipt clipboard", e)
			}
			file, e := os.Create(filepath.Join(f.Evidence, "vector167-"+language+"-"+strconv.Itoa(width)+"-failure.png"))
			if e != nil {
				t.Fatal(e)
			}
			e = png.Encode(file, frame.Image())
			file.Close()
			if e != nil {
				t.Fatal(e)
			}
		}
	}
	bad.nativeReadFailure.Open = false
	failurePath := filepath.Join(f.Evidence, "vector167-ui-failed-read-receipt.json")
	s.exportDataNativeEvidence(ui.Services{}, bad, &bad.nativeReadFailure, func(mygo.SaveDialogOptions) (string, error) { return failurePath, nil }, "导出完整回执", "failed-read.json")
	until = time.Now().Add(30 * time.Second)
	for bad.nativeReadFailure.Results != nil && time.Now().Before(until) {
		s.Consume(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	raw, e = os.ReadFile(failurePath)
	if e != nil || string(raw) != failure {
		t.Fatal("failed original receipt export", e)
	}
	failedRequest := bad.request
	s.Load(ui.Services{}, bad, true)
	if bad.loading || bad.request != failedRequest || bad.nativeReadFailure.JSON != failure {
		t.Fatal("retired failure replayed")
	}
	s.Close(bad)
	if bad.nativeReadFailure.JSON != "" || bad.nativeReadFailure.Results != nil {
		t.Fatal("failed read cache retained on close")
	}
	d.selectorDraft = selection
	s.applyDataSelector(ui.Services{}, d)
	active.ProfileID = 999
	var parked mysqlDataResult
	select {
	case parked = <-d.results:
	case <-time.After(30 * time.Second):
		t.Fatal("parked search")
	}
	cached = d.page
	ready := make(chan mysqlDataResult, 1)
	ready <- parked
	d.results = ready
	s.Consume(ui.Services{})
	if !d.loading || d.page != cached {
		t.Fatal("parked search consumed")
	}
	active.ProfileID = 167
	s.Consume(ui.Services{})
	wait()
	s.Load(ui.Services{}, d, true)
	select {
	case parked = <-d.results:
	case <-time.After(30 * time.Second):
		t.Fatal("generation search")
	}
	cached = d.page
	active.Generation++
	ready = make(chan mysqlDataResult, 1)
	ready <- parked
	d.results = ready
	s.Consume(ui.Services{})
	if d.loading || d.page != cached || d.err == "" {
		t.Fatal("stale search replaced original cache")
	}
	s.Close(d)
	if d.page != nil || d.runtimeLease != nil || d.nativeReadReceipt.JSON != "" {
		t.Fatal("search document retained cache")
	}
	value := map[string]any{"object": object, "search_page": searchPage, "entity": full, "invalid_no_dispatch": true, "history_no_replay": true, "search_not_entity": true, "original_receipt_copy_export": true, "parked_completion_original": true, "generation_mismatch_preserves_cache": true, "close_releases_lease": true, "native_desktop": false, "native_failure_copy_export": true, "failure_no_replay": true}
	raw, e = json.MarshalIndent(value, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.Evidence, "vector167-ui.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(string(raw), "12345") {
		t.Fatal("original entity evidence")
	}
}
