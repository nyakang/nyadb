package dataworkspace

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/victoriametrics"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestVictoriaMetricsNativeDataSharedGridOriginalFieldsAndGeneration(t *testing.T) {
	if os.Getenv("NYADB_VICTORIAMETRICS_IT") != "1" {
		t.Skip("owned native fixture required")
	}
	handle, e := victoriametrics.OpenScopedSession(context.Background(), 1422, connections.VictoriaMetricsConfig{Endpoint: os.Getenv("NYADB_VM_ENDPOINT"), Auth: "basic", Username: "fixture"}, os.Getenv("NYADB_VM_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer handle.Close()
	active := Session{ProfileID: 1422, Generation: 1, Connected: true}
	runtime := contract.ComposeData(handle)
	s := New(Dependencies{NamespaceLabel: func(contract.NamespaceRef) string { return "metrics" }, Session: func() Session { return active }, SessionFor: func(id int64) Session { return Session{ProfileID: id, Generation: active.Generation, Connected: true} }, RuntimeFor: func(int64) Runtime { return runtime }, Inspector: InspectorDependencies{Session: func() Session { return active }}})
	defer s.CloseAll()
	wait := func(d *Document) {
		t.Helper()
		until := time.Now().Add(20 * time.Second)
		for d.Busy() && time.Now().Before(until) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		if d.Busy() || d.err != "" {
			t.Fatal("shared metric grid", d.err)
		}
	}
	object := handle.Namespace("").Object("metric", "native138_metric")
	a, b := s.OpenObject(1, object, handle.Capabilities()), s.OpenObject(2, object, handle.Capabilities())
	a.limit = 2
	b.limit = 1
	s.Load(ui.Services{}, a, false)
	wait(a)
	s.Load(ui.Services{}, b, false)
	wait(b)
	if len(a.page.Rows) != 2 || !a.page.HasMore || !a.page.LiveRead || a.page.StableOrder || a.page.Editable == nil || *a.page.Editable || len(a.columns) != 8 || a.page.NativeReadJSON == "" {
		t.Fatal("metric shared grid semantics")
	}
	if a.object.Catalog != "" || a.object.Schema != "" || a.database != "metrics" {
		t.Fatal("display label became namespace")
	}
	for _, col := range a.columns {
		if col.Sortable {
			t.Fatal("SQL sort offered")
		}
	}
	if len(s.filterColumns(a, a.page.Columns)) != 0 || a.capabilities.EditableTables || a.capabilities.Import || !a.capabilities.Export || a.capabilities.JSONL {
		t.Fatal("unverified tools offered")
	}
	s.changeMySQLDataPage(ui.Services{}, a, 2)
	wait(a)
	if len(a.page.Rows) != 1 || a.page.HasMore || len(b.page.Rows) != 1 || b.page.Offset != 0 {
		t.Fatal("paging changed sibling")
	}
	s.changeMySQLDataPage(ui.Services{}, a, 0)
	wait(a)
	original := a.page
	active.ProfileID = 1423
	s.Load(ui.Services{}, a, true)
	until := time.Now().Add(15 * time.Second)
	for len(a.results) == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	s.Consume(ui.Services{})
	if !a.loading || a.page != original {
		t.Fatal("parked metric result consumed")
	}
	active.ProfileID = 1422
	wait(a)
	original = a.page
	s.Load(ui.Services{}, a, true)
	active.Generation++
	until = time.Now().Add(15 * time.Second)
	for a.Busy() && time.Now().Before(until) {
		s.Consume(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	if a.Busy() || a.page != original {
		t.Fatal("generation mismatch replaced original metric page")
	}
	active.Generation = 1
	largeObject := handle.Namespace("").Object("metric", "native142_large")
	large := s.OpenObject(3, largeObject, handle.Capabilities())
	s.Load(ui.Services{}, large, false)
	wait(large)
	large.selectedRow, large.grid.Cells.Cursor = 0, "long_label"
	panel := s.inspectorPanel(large)
	s.inspector.LoadInfo(panel, nil, false)
	s.inspector.LoadCount(panel, nil)
	s.inspector.LoadChunk(panel, nil)
	until = time.Now().Add(20 * time.Second)
	for (panel.InfoLoading() || panel.CountLoading() || panel.ChunkLoading()) && time.Now().Before(until) {
		s.Consume(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	if panel.Info() == nil || panel.Info().Engine != "VictoriaMetrics" || panel.Count() == nil || *panel.Count() != 1 || panel.ChunkError() != "" || panel.ChunkNext() != 1024 {
		t.Fatal("original metric inspector", panel.InfoError(), panel.CountError(), panel.ChunkError(), panel.Count(), panel.ChunkNext())
	}
	defer i18n.SetLocaleFunc(nil)
	for _, lang := range []string{"en", "zh-Hans"} {
		i18n.SetLocaleFunc(func() string { return lang })
		for _, size := range [][2]int{{1280, 800}, {720, 520}} {
			tester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, large); s.Modals(c) }, size[0], size[1])
			tester.Frame()
			if !tester.HasText(locales.Text("每页重新读取回看窗口内的样本；翻页期间可能重复或遗漏样本，系列数不是样本行数。")) {
				t.Fatal("missing native read scope")
			}
			path := filepath.Join(os.Getenv("NYADB_VM_EVIDENCE"), fmt.Sprintf("native142-grid-%s-%d.png", lang, size[0]))
			f, e := os.Create(path)
			if e != nil {
				t.Fatal(e)
			}
			e = png.Encode(f, tester.Image())
			f.Close()
			if e != nil {
				t.Fatal(e)
			}
		}
	}
	raw, e := json.MarshalIndent(map[string]any{"native_desktop": false, "shared_grid": true, "no_mutation_filter_sort": true, "parked_reads": true, "generation_mismatch_preserves_cache": true, "bounded_original_fields": true, "label": strings.Repeat("猫😀", 1100), "page": large.page}, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(os.Getenv("NYADB_VM_EVIDENCE"), "native142-workspace.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
	s.Close(large)
	if large.page != nil {
		t.Fatal("closed data page retained")
	}
}
