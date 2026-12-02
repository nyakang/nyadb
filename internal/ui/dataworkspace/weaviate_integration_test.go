package dataworkspace

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/weaviate"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestWeaviateNativeDataSharedGridInspectorParkAndGeneration(t *testing.T) {
	if os.Getenv("NYADB_WEAVIATE_IT") != "1" {
		t.Skip("requires owned original Weaviate")
	}
	cfg := connections.WeaviateConfig{Endpoint: os.Getenv("NYADB_WEAVIATE_ENDPOINT"), Auth: "token"}
	secret, dir := os.Getenv("NYADB_WEAVIATE_TOKEN"), os.Getenv("NYADB_WEAVIATE_EVIDENCE")
	if secret == "" || dir == "" {
		t.Fatal("incomplete fixture")
	}
	ctx := context.Background()
	admin, e := weaviate.Open(ctx, cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close()
	run := func(path string, body any) {
		t.Helper()
		raw, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = admin.Do(ctx, weaviate.Request{Method: "POST", Path: path, Body: raw}); e != nil {
			t.Fatal(e)
		}
	}
	run("/v1/schema", map[string]any{"class": "DataWorkspaceObjects", "vectorizer": "none", "properties": []any{map[string]any{"name": "text", "dataType": []string{"text"}}}})
	for i, text := range []string{strings.Repeat("猫😀", 1100), "second", "third"} {
		run("/v1/objects", map[string]any{"class": "DataWorkspaceObjects", "id": fmt.Sprintf("00000000-0000-4000-8000-%012d", 701+i), "properties": map[string]any{"text": text}, "vector": []int{1, 2, 3}})
	}
	handle, e := weaviate.OpenScopedSession(ctx, 134, cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	defer handle.Close()
	object := handle.Namespace("").Object("collection", "DataWorkspaceObjects")
	active := Session{ProfileID: 134, Generation: 1, Connected: true}
	runtime := contract.ComposeData(handle)
	s := New(Dependencies{NamespaceLabel: func(contract.NamespaceRef) string { return "Weaviate" }, Session: func() Session { return active }, SessionFor: func(id int64) Session { return Session{ProfileID: id, Generation: active.Generation, Connected: true} }, RuntimeFor: func(int64) Runtime { return runtime }, Inspector: InspectorDependencies{Session: func() Session { return active }}})
	defer s.CloseAll()
	a, b := s.OpenObject(1, object, handle.Capabilities()), s.OpenObject(2, object, handle.Capabilities())
	a.limit, b.limit = 1, 1
	wait := func(d *Document) {
		t.Helper()
		end := time.Now().Add(30 * time.Second)
		for d.Busy() && time.Now().Before(end) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		if d.Busy() || d.err != "" {
			t.Fatal("native data did not settle", d.err)
		}
	}
	s.Load(ui.Services{}, a, false)
	wait(a)
	s.Load(ui.Services{}, b, false)
	wait(b)
	if len(a.columns) != 8 || len(a.page.Rows) != 1 || !a.page.HasMore || a.page.Editable == nil || *a.page.Editable || !a.page.LiveRead || a.page.StableOrder || a.page.NativeReadJSON == "" {
		t.Fatal("native shared grid projection")
	}
	if a.page.RowRefs[0].Database != a.database || a.database != "Weaviate" || a.object.Catalog != "" || a.object.Schema != "" {
		t.Fatal("presentation label changed qualified identity")
	}
	for _, col := range a.columns {
		if col.Sortable {
			t.Fatal("unsupported sort")
		}
	}
	if len(s.filterColumns(a, a.page.Columns)) != 0 || a.capabilities.EditableTables || !a.capabilities.Export || !a.capabilities.JSONL || a.capabilities.Import {
		t.Fatal("unsupported tools")
	}
	first := a.page.Rows[0][0].Text
	s.changeMySQLDataPage(ui.Services{}, a, 1)
	wait(a)
	if a.page.Rows[0][0].Text == first || b.page.Rows[0][0].Text != first {
		t.Fatal("sibling paging")
	}
	s.changeMySQLDataPage(ui.Services{}, a, 0)
	wait(a)
	a.selectedRow, a.grid.Cells.Cursor = 0, "properties"
	panel := s.inspectorPanel(a)
	s.inspector.LoadInfo(panel, nil, false)
	s.inspector.LoadCount(panel, nil)
	s.inspector.LoadChunk(panel, nil)
	end := time.Now().Add(30 * time.Second)
	for (panel.InfoLoading() || panel.CountLoading() || panel.ChunkLoading()) && time.Now().Before(end) {
		s.Consume(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	if panel.Info() == nil || panel.Info().Engine != "Weaviate" || panel.Count() == nil || *panel.Count() != 3 || panel.ChunkError() != "" || panel.ChunkNext() != 1024 {
		t.Fatal("native inspector", panel.Info(), panel.Count(), panel.ChunkNext(), panel.InfoError(), panel.CountError(), panel.ChunkError())
	}
	fullPath := filepath.Join(dir, "native135-ui-full.jsonl")
	s.SetFiles(func(string) (string, error) { return fullPath, nil }, func(path string, write func(io.Writer) error) error {
		f, e := os.Create(path)
		if e != nil {
			return e
		}
		defer f.Close()
		return write(f)
	})
	s.ExportJSONL(ui.Services{}, a)
	wait(a)
	full, e := os.ReadFile(fullPath)
	if e != nil || bytes.Count(full, []byte{'\n'}) != 3 || !bytes.Contains(full, []byte(strings.Repeat("猫😀", 1100))) {
		t.Fatal("full JSONL was limited to page/preview", e)
	}
	pagePath := filepath.Join(dir, "native135-ui-page.csv")
	s.openDataExport(a)
	a.transfer.ExportPath = pagePath
	a.transfer.Format = "CSV"
	a.transfer.Included = map[string]bool{"properties": true}
	s.startDataExport(ui.Services{}, a)
	wait(a)
	csvBytes, e := os.ReadFile(pagePath)
	if e != nil || !a.transfer.Completed || a.transfer.Err != "" {
		t.Fatal("page export failed", e, a.transfer.Err)
	}
	csvRows, e := csv.NewReader(bytes.NewReader(csvBytes)).ReadAll()
	if e != nil || len(csvRows) != 2 || len(csvRows[1]) != 1 || !strings.Contains(csvRows[1][0], strings.Repeat("猫😀", 1100)) {
		t.Fatal("page export did not resolve complete field", e)
	}
	s.closeDataTransfer(a)
	defer i18n.SetLocaleFunc(nil)
	for _, lang := range []string{"zh-Hans", "en"} {
		i18n.SetLocaleFunc(func() string { return lang })
		for _, size := range [][2]int{{1280, 800}, {720, 520}} {
			tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, a) }, size[0], size[1])
			tt.Frame()
			if !tt.HasText(locales.Text("实时分页可能重复或遗漏记录；集合计数独立读取。")) {
				t.Fatal("missing live read description", lang)
			}
			f, e := os.Create(filepath.Join(dir, "data135-"+lang+"-"+strconv.Itoa(size[0])+"x"+strconv.Itoa(size[1])+".png"))
			if e != nil {
				t.Fatal(e)
			}
			e = png.Encode(f, tt.Image())
			f.Close()
			if e != nil {
				t.Fatal(e)
			}
		}
	}
	changed, _ := json.Marshal(map[string]any{"class": "DataWorkspaceObjects", "id": "00000000-0000-4000-8000-000000000701", "properties": map[string]any{"text": strings.Repeat("猫😀", 1100) + "changed suffix"}, "vector": []int{1, 2, 3}})
	if _, e = admin.Do(ctx, weaviate.Request{Method: "PUT", Path: "/v1/objects/DataWorkspaceObjects/00000000-0000-4000-8000-000000000701", Body: changed}); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(pagePath, []byte("preserve original destination"), 0600); e != nil {
		t.Fatal(e)
	}
	s.openDataExport(a)
	a.transfer.ExportPath = pagePath
	a.transfer.Format = "CSV"
	a.transfer.Included = map[string]bool{"properties": true}
	s.startDataExport(ui.Services{}, a)
	wait(a)
	preserved, e := os.ReadFile(pagePath)
	if e != nil || string(preserved) != "preserve original destination" || a.transfer.Err == "" || a.transfer.Completed {
		t.Fatal("stale page export replaced destination", e, a.transfer.Err)
	}
	s.closeDataTransfer(a)
	s.Load(ui.Services{}, a, true)
	active.ProfileID = 999
	var parked mysqlDataResult
	select {
	case parked = <-a.results:
	case <-time.After(30 * time.Second):
		t.Fatal("parked read stalled")
	}
	cached := a.page
	ready := make(chan mysqlDataResult, 1)
	ready <- parked
	a.results = ready
	s.Consume(ui.Services{})
	if !a.loading || a.page != cached {
		t.Fatal("parked completion replaced cached data")
	}
	active.ProfileID = 134
	s.Consume(ui.Services{})
	wait(a)
	s.Close(a)
	if a.page != nil || a.runtimeLease != nil || panel.chunkLoader != nil {
		t.Fatal("close retained original document")
	}
	s.Load(ui.Services{}, b, true)
	select {
	case parked = <-b.results:
	case <-time.After(30 * time.Second):
		t.Fatal("generation read stalled")
	}
	cached = b.page
	active.Generation++
	ready = make(chan mysqlDataResult, 1)
	ready <- parked
	b.results = ready
	s.Consume(ui.Services{})
	if b.loading || b.page != cached || b.err == "" {
		t.Fatal("old generation replaced cached data")
	}
	raw, _ := json.MarshalIndent(map[string]any{"object": object, "shared_grid": true, "complete_jsonl_export": true, "page_export_resolves_original": true, "stale_export_preserves_destination": true, "separate_count": true, "bounded_field": true, "parked_completion": true, "generation_mismatch_preserves_cache": true, "close_releases_lease": true}, "", "  ")
	if e = os.WriteFile(filepath.Join(dir, "native134-ui.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
