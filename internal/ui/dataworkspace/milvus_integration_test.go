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

func TestMilvusDataSharedGridOriginalRowsAndLifecycle(t *testing.T) {
	if os.Getenv("NYADB_MILVUS_DATA_IT") != "1" {
		t.Skip("owned native Milvus data fixture required")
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
		t.Fatal("invalid native fixture")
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
			t.Fatal("native readiness", e)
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
	run("databases/create", map[string]any{"dbName": "ui166"})
	run("collections/create", map[string]any{"dbName": "ui166", "collectionName": "grid166", "dimension": 2, "metricType": "COSINE", "idType": "Int64", "autoID": false, "params": map[string]any{"consistencyLevel": "Strong"}})
	long := strings.Repeat("猫😀", 1200)
	run("entities/insert", map[string]any{"dbName": "ui166", "collectionName": "grid166", "data": []any{map[string]any{"id": json.Number("9007199254740993"), "vector": []int{1, 0}, "title": long, "payload": map[string]any{"label": "native; 猫\nnext"}}}})
	handle, e := milvus.OpenScopedSession(ctx, 166, cfg, f.Password)
	if e != nil {
		t.Fatal(e)
	}
	defer handle.Close()
	object := handle.Namespace("ui166").Object("table", "grid166")
	active := Session{ProfileID: 166, Generation: 1, Connected: true}
	runtime := contract.ComposeData(handle)
	s := New(Dependencies{Session: func() Session { return active }, SessionFor: func(id int64) Session { return Session{ProfileID: id, Generation: active.Generation, Connected: true} }, RuntimeFor: func(int64) Runtime { return runtime }, Inspector: InspectorDependencies{Session: func() Session { return active }}})
	defer s.CloseAll()
	a, b := s.OpenObject(1, object, handle.Capabilities()), s.OpenObject(2, object, handle.Capabilities())
	wait := func(d *Document) {
		t.Helper()
		end := time.Now().Add(30 * time.Second)
		for d.Busy() && time.Now().Before(end) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		if d.Busy() || d.err != "" {
			t.Fatal("native grid did not settle", d.err)
		}
	}
	s.Load(ui.Services{}, a, false)
	wait(a)
	s.Load(ui.Services{}, b, false)
	wait(b)
	if len(a.page.Rows) != 1 || a.page.NativeReadJSON == "" || a.page.Editable == nil || !*a.page.Editable || !a.page.LiveRead || a.page.StableOrder {
		t.Fatal("native grid semantics")
	}
	key, title := slices.Index(a.page.Columns, "id"), slices.Index(a.page.Columns, "title")
	if key < 0 || title < 0 || a.page.Rows[0][key].Value.Kind != contract.Integer || a.page.Rows[0][key].Text != "9007199254740993" || !a.page.Rows[0][title].Truncated {
		t.Fatal("native exact id or bounded preview")
	}
	for _, c := range a.columns {
		if c.Sortable {
			t.Fatal("unsupported sort")
		}
	}
	if len(s.filterColumns(a, a.page.Columns)) != 0 || !a.capabilities.EditableTables || a.capabilities.Import || a.capabilities.Export {
		t.Fatal("unsupported tools exposed")
	}
	full, e := s.runtimeFor(a).RowReader(ctx, 166, "ui166", "grid166", *a.page.RowRefs[0])
	if e != nil || !dataCompleteRowMatches(a.page.RowSnapshots[0], full) || full.Values["title"].Text != long {
		t.Fatal("complete original row", e)
	}
	a.selectedRow, a.grid.Cells.Cursor = 0, "title"
	panel := s.inspectorPanel(a)
	s.inspector.LoadInfo(panel, nil, false)
	s.inspector.LoadCount(panel, nil)
	s.inspector.LoadChunk(panel, nil)
	end := time.Now().Add(30 * time.Second)
	for (panel.InfoLoading() || panel.CountLoading() || panel.ChunkLoading()) && time.Now().Before(end) {
		s.Consume(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	if panel.Info() == nil || panel.Info().Engine != "Milvus" || panel.Count() == nil || *panel.Count() != 1 || panel.ChunkError() != "" || panel.ChunkNext() != 1024 {
		t.Fatal("native inspector", panel.InfoError(), panel.CountError(), panel.ChunkError())
	}
	original := a.page.NativeReadJSON
	defer i18n.SetLocaleFunc(nil)
	for _, language := range []string{"en", "zh-Hans"} {
		i18n.SetLocaleFunc(func() string { return language })
		for _, size := range [][2]int{{1280, 800}, {720, 520}} {
			for _, view := range []string{"grid", "receipt"} {
				a.nativeReadReceipt.JSON = original
				a.nativeReadReceipt.Open = view == "receipt"
				tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, a); s.Modals(c) }, size[0], size[1])
				tt.SetLocale(language)
				tt.Frame()
				if view == "grid" && !tt.HasText(locales.Text("实时分页可能重复或遗漏记录；集合计数独立读取。")) {
					t.Fatal("live observation notice missing")
				}
				if view == "receipt" {
					if e := tt.Click(locales.Text("复制完整回执")); e != nil || tt.Clipboard() != original {
						t.Fatal("original receipt clipboard", e)
					}
				}
				path := filepath.Join(f.Evidence, "data166-"+language+"-"+strconv.Itoa(size[0])+"-"+view+".png")
				image, e := os.Create(path)
				if e != nil {
					t.Fatal(e)
				}
				e = png.Encode(image, tt.Image())
				image.Close()
				if e != nil {
					t.Fatal(e)
				}
			}
		}
	}
	a.nativeReadReceipt.Open = false
	exportPath := filepath.Join(f.Evidence, "data166-ui-read-receipt.json")
	s.exportDataNativeEvidence(ui.Services{}, a, &a.nativeReadReceipt, func(mygo.SaveDialogOptions) (string, error) { return exportPath, nil }, "导出完整回执", "read.json")
	end = time.Now().Add(30 * time.Second)
	for a.nativeReadReceipt.Results != nil && time.Now().Before(end) {
		s.Consume(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	exported, e := os.ReadFile(exportPath)
	if e != nil || string(exported) != original {
		t.Fatal("original receipt export", e)
	}
	s.Load(ui.Services{}, a, true)
	active.ProfileID = 999
	var parked mysqlDataResult
	select {
	case parked = <-a.results:
	case <-time.After(30 * time.Second):
		t.Fatal("parked native read")
	}
	cached := a.page
	ready := make(chan mysqlDataResult, 1)
	ready <- parked
	a.results = ready
	s.Consume(ui.Services{})
	if !a.loading || a.page != cached {
		t.Fatal("parked read replaced cache")
	}
	active.ProfileID = 166
	s.Consume(ui.Services{})
	wait(a)
	s.Load(ui.Services{}, b, true)
	select {
	case parked = <-b.results:
	case <-time.After(30 * time.Second):
		t.Fatal("generation read")
	}
	cached = b.page
	active.Generation++
	ready = make(chan mysqlDataResult, 1)
	ready <- parked
	b.results = ready
	s.Consume(ui.Services{})
	if b.loading || b.page != cached || b.err == "" {
		t.Fatal("old generation replaced cache")
	}
	s.Close(a)
	if a.page != nil || a.runtimeLease != nil || panel.chunkLoader != nil {
		t.Fatal("close retained lease/cache")
	}
	value := map[string]any{"object": object, "shared_grid": true, "full_original_row": full, "parked_completion_original": true, "generation_mismatch_preserves_cache": true, "close_releases_lease": true, "original_receipt_clipboard_export": true, "native_desktop": false}
	raw, e = json.MarshalIndent(value, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.Evidence, "data166-ui.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
