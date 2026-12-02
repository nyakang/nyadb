package dataworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/chromadb"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestChromaNativeDataSharedGridSelectorInspectorParkGenerationAndClose(t *testing.T) {
	if os.Getenv("NYADB_CHROMA_IT") != "1" {
		t.Skip("requires owned original ChromaDB")
	}
	cfg := connections.ChromaConfig{Endpoint: os.Getenv("NYADB_CHROMA_ENDPOINT"), Auth: "token"}
	secret := os.Getenv("NYADB_CHROMA_TOKEN")
	directory := os.Getenv("NYADB_CHROMA_EVIDENCE")
	if cfg.Endpoint == "" || secret == "" || directory == "" {
		t.Fatal("incomplete fixture")
	}
	ctx := context.Background()
	admin, e := chromadb.Open(ctx, cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close()
	prefix := "/api/v2/tenants/default_tenant/databases/default_database/collections"
	run := func(method, path string, body any) chromadb.Receipt {
		t.Helper()
		var raw []byte
		if body != nil {
			raw, e = json.Marshal(body)
			if e != nil {
				t.Fatal(e)
			}
		}
		r, e := admin.Do(ctx, chromadb.Request{Method: method, Path: path, Body: raw})
		if e != nil {
			t.Fatal("native fixture", e)
		}
		return r
	}
	run("POST", prefix, map[string]any{"name": "native126-ui"})
	collection, _, e := admin.Collection(ctx, "native126-ui")
	if e != nil {
		t.Fatal(e)
	}
	run("POST", prefix+"/"+collection.ID+"/add", map[string]any{"ids": []string{"one", "two", "three"}, "embeddings": [][]int{{1, 0}, {0, 1}, {1, 1}}, "documents": []any{strings.Repeat("猫😀", 1100), "selected second", nil}, "metadatas": []any{map[string]any{"tag": "selected", "big": json.Number("9007199254740993")}, map[string]any{"tag": "selected"}, nil}})
	handle, e := chromadb.OpenScopedSession(ctx, 126, cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	defer handle.Close()
	object := handle.Namespace("default_database").Object("collection", collection.ID)
	active := Session{ProfileID: 126, Generation: 1, Connected: true}
	runtime := contract.ComposeData(handle)
	s := New(Dependencies{Session: func() Session { return active }, SessionFor: func(id int64) Session { return Session{ProfileID: id, Generation: active.Generation, Connected: true} }, RuntimeFor: func(int64) Runtime { return runtime }, Inspector: InspectorDependencies{Session: func() Session { return active }}})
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
	if len(a.columns) != 5 || len(a.page.Rows) != 1 || a.page.Editable == nil || *a.page.Editable || !a.page.LiveRead || a.page.StableOrder || a.page.NativeReadJSON == "" {
		t.Fatal("shared native grid projection lost")
	}
	first := a.page.Rows[0][0].Text
	for _, column := range a.columns {
		if column.Sortable {
			t.Fatal("unsupported sort exposed")
		}
	}
	if len(s.filterColumns(a, a.page.Columns)) != 0 || slices.Contains(a.exportFormats, "sql") || a.capabilities.EditableTables || a.capabilities.Import || !a.capabilities.Export || !a.capabilities.JSONL {
		t.Fatal("unsupported tools exposed")
	}
	if _, e = mysqlDataSQLSelection(a, false); !errors.Is(e, contract.ErrUnsupported) {
		t.Fatal("native grid invented INSERT SQL", e)
	}
	s.changeMySQLDataPage(ui.Services{}, a, 1)
	wait(a)
	if a.page.Rows[0][0].Text == first || b.page.Rows[0][0].Text != first {
		t.Fatal("offset paging altered sibling")
	}
	a.selectorDraft = `{"where":{"big":{"$eq":9007199254740993}}}`
	s.applyDataSelector(ui.Services{}, a)
	wait(a)
	if len(a.page.Rows) != 1 || a.page.Rows[0][0].Text != "one" {
		t.Fatal("exact native where failed")
	}
	a.selectedRow, a.grid.Cells.Cursor = 0, "document"
	panel := s.inspectorPanel(a)
	s.inspector.LoadInfo(panel, nil, false)
	s.inspector.LoadCount(panel, nil)
	s.inspector.LoadChunk(panel, nil)
	end := time.Now().Add(30 * time.Second)
	for (panel.InfoLoading() || panel.CountLoading() || panel.ChunkLoading()) && time.Now().Before(end) {
		s.Consume(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	if panel.Info() == nil || panel.Info().Engine != "ChromaDB" || panel.Count() == nil || *panel.Count() != 3 || panel.ChunkError() != "" || panel.ChunkNext() != 1024 {
		t.Fatal("native inspector failed", panel.InfoError(), panel.CountError(), panel.ChunkError())
	}
	tester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, a) }, 1280, 800)
	if e = clickDataToolbar(tester, locales.Text("ChromaDB 过滤")); e != nil {
		t.Fatal(e)
	}
	input := func(raw string) {
		t.Helper()
		if e := tester.Click(locales.Text("ChromaDB 过滤 JSON")); e != nil {
			t.Fatal(e)
		}
		tester.Key(ui.Cmd, ui.KeyA)
		tester.Type(raw)
		tester.Frame()
	}
	page, request := a.page, a.request
	input(`{"where":{},"where":{}}`)
	if e = tester.Click(locales.Text("应用 ChromaDB 过滤")); e != nil {
		t.Fatal(e)
	}
	if a.selectorError == "" || a.page != page || a.request != request || a.loading {
		t.Fatal("invalid native filter replaced cache")
	}
	const filter = `{"where":{"tag":"selected"},"where_document":{"$contains":"second"}}`
	input(filter)
	if e = tester.Click(locales.Text("应用 ChromaDB 过滤")); e != nil {
		t.Fatal(e)
	}
	wait(a)
	if len(a.page.Rows) != 1 || a.page.Rows[0][0].Text != "two" || !strings.Contains(mysqlDataFilterStatus(a), "ChromaDB") {
		t.Fatal("native filter mislabeled")
	}
	exportPath := filepath.Join(directory, "native127-ui-full.jsonl")
	s.SetFiles(func(string) (string, error) { return exportPath, nil }, func(path string, write func(io.Writer) error) error {
		file, e := os.Create(path)
		if e != nil {
			return e
		}
		defer file.Close()
		return write(file)
	})
	s.ExportJSONL(ui.Services{}, a)
	wait(a)
	exported, e := os.ReadFile(exportPath)
	if e != nil || bytes.Count(exported, []byte{'\n'}) != 3 || !bytes.Contains(exported, []byte("9007199254740993")) || !bytes.Contains(exported, []byte(strings.Repeat("猫😀", 1100))) {
		t.Fatal("full native JSONL inherited current filter/page or truncated", e)
	}
	page, request = a.page, a.request
	s.restoreDataHistory(a, a.tools.history[0])
	if a.loading || a.page != page || a.request != request || a.selectorDraft != filter {
		t.Fatal("history replayed native read")
	}
	s.applyDataSelector(ui.Services{}, a)
	wait(a)
	defer i18n.SetLocaleFunc(nil)
	for _, language := range []string{"zh-Hans", "en"} {
		i18n.SetLocaleFunc(func() string { return language })
		for _, size := range [][2]int{{1280, 800}, {720, 520}} {
			for _, view := range []string{"grid", "filter"} {
				a.selectorOpen = view == "filter"
				tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, a) }, size[0], size[1])
				tt.Frame()
				if !tt.HasText(locales.Text("OFFSET 读取实时数据；翻页和重读期间数据变化可能导致行重复或遗漏。")) {
					t.Fatal("native offset pagination mislabeled", language)
				}
				if !tt.HasText(locales.Text("实时分页可能重复或遗漏记录；表格导出使用当前过滤，完整 JSONL 与计数覆盖整个集合。")) {
					t.Fatal("live read scope missing", language)
				}
				if view == "filter" {
					for _, label := range []string{"ChromaDB 过滤 JSON", "应用 ChromaDB 过滤", "清除 ChromaDB 过滤"} {
						rect, ok := tt.Find(locales.Text(label))
						if !ok || rect.X < 0 || rect.Y < 0 || rect.X+rect.W > float32(size[0])+1 || rect.Y+rect.H > float32(size[1])+1 {
							t.Fatal("native filter control clipped", language, size, label, rect)
						}
					}
				}
				f, e := os.Create(filepath.Join(directory, "data126-"+language+"-"+strconv.Itoa(size[0])+"x"+strconv.Itoa(size[1])+"-"+view+".png"))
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
	}
	s.Load(ui.Services{}, a, true)
	active.ProfileID = 999
	var parked mysqlDataResult
	select {
	case parked = <-a.results:
	case <-time.After(30 * time.Second):
		t.Fatal("native parked read stalled")
	}
	cached := a.page
	ready := make(chan mysqlDataResult, 1)
	ready <- parked
	a.results = ready
	s.Consume(ui.Services{})
	if !a.loading || a.page != cached {
		t.Fatal("parked original read replaced cache")
	}
	active.ProfileID = 126
	s.Consume(ui.Services{})
	wait(a)
	s.Close(a)
	if a.page != nil || a.runtimeLease != nil || panel.chunkLoader != nil {
		t.Fatal("close retained cache or lease")
	}
	s.Load(ui.Services{}, b, true)
	select {
	case parked = <-b.results:
	case <-time.After(30 * time.Second):
		t.Fatal("native generation read stalled")
	}
	cached = b.page
	active.Generation++
	ready = make(chan mysqlDataResult, 1)
	ready <- parked
	b.results = ready
	s.Consume(ui.Services{})
	if b.loading || b.page != cached || b.err == "" {
		t.Fatal("old-generation read replaced cache")
	}
	raw, _ := json.MarshalIndent(map[string]any{"object": object, "shared_grid": true, "native_filter": filter, "count_ignores_filter": true, "parked_completion_original": true, "generation_mismatch_preserves_cache": true, "close_releases_lease": true}, "", "  ")
	if e = os.WriteFile(filepath.Join(directory, "native126-ui.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
