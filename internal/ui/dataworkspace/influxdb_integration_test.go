package dataworkspace

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/influxdb"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestInfluxDBNativeDataSharedGridAndOriginalExports(t *testing.T) {
	if os.Getenv("NYADB_INFLUXDB_IT") != "1" {
		t.Skip("owned native fixture required")
	}
	var fixture struct {
		Cases []struct {
			Name, Secret, Database string
			Config                 connections.InfluxDBConfig
		}
		Evidence string
	}
	raw, e := os.ReadFile(os.Getenv("NYADB_INFLUXDB_FIXTURE"))
	if e != nil || json.Unmarshal(raw, &fixture) != nil || fixture.Evidence == "" {
		t.Fatal("invalid owned native fixture")
	}
	for _, cfg := range fixture.Cases {
		if cfg.Name != "v1" && cfg.Name != "v2" {
			continue
		}
		t.Run(cfg.Name, func(t *testing.T) {
			cfg.Config.Database = cfg.Database
			handle, e := influxdb.OpenScopedSession(context.Background(), 1562, cfg.Config, cfg.Secret, influxdb.InfluxQL)
			if e != nil {
				t.Fatal(e)
			}
			defer handle.Close()
			active := Session{ProfileID: 1562, Generation: 1, Connected: true}
			runtime := contract.ComposeData(handle)
			s := New(Dependencies{NamespaceLabel: func(contract.NamespaceRef) string { return "visible label" }, Session: func() Session { return active }, SessionFor: func(id int64) Session { return Session{ProfileID: id, Generation: active.Generation, Connected: true} }, RuntimeFor: func(int64) Runtime { return runtime }, Inspector: InspectorDependencies{Session: func() Session { return active }, Profile: func(id int64) (connections.Profile, bool) {
				return connections.Profile{ID: id, Kind: connections.Kind("influxdb"), Name: "original InfluxDB"}, true
			}}})
			defer s.CloseAll()
			wait := func(d *Document) {
				t.Helper()
				until := time.Now().Add(25 * time.Second)
				for d.Busy() && time.Now().Before(until) {
					s.Consume(ui.Services{})
					time.Sleep(time.Millisecond)
				}
				if d.Busy() || d.err != "" {
					t.Fatal("native shared grid did not settle", d.err)
				}
			}
			object := handle.Namespace(cfg.Database).Object("table", "grid156")
			a, b := s.OpenObject(15620, object, handle.Capabilities()), s.OpenObject(15621, object, handle.Capabilities())
			a.limit = 3
			b.limit = 1
			s.Load(ui.Services{}, a, false)
			wait(a)
			s.Load(ui.Services{}, b, false)
			wait(b)
			if a.object.Catalog != cfg.Database || a.object.Schema != "" || a.database != "visible label" || a.page.Database != cfg.Database || len(a.page.Rows) != 3 || !a.page.HasMore || !a.page.LiveRead || a.page.StableOrder || a.page.Editable == nil || *a.page.Editable || a.page.NativeReadJSON == "" {
				t.Fatal("qualified shared data page")
			}
			for _, column := range a.columns {
				if column.Sortable != (column.ID == "time") {
					t.Fatal("non-native sorting offered", column.ID)
				}
			}
			if len(s.filterColumns(a, a.page.Columns)) != 0 || a.capabilities.EditableTables != (cfg.Config.Version == 1) || a.capabilities.Import || !a.capabilities.Export || !a.capabilities.Count {
				t.Fatal("incorrect bound tools")
			}
			s.changeMySQLDataPage(ui.Services{}, a, 3)
			wait(a)
			if a.page.Offset != 3 || b.page.Offset != 0 || len(b.page.Rows) != 1 {
				t.Fatal("paging changed sibling")
			}
			s.changeMySQLDataPage(ui.Services{}, a, 0)
			wait(a)
			original := a.page
			active.ProfileID = 999
			s.Load(ui.Services{}, a, true)
			until := time.Now().Add(20 * time.Second)
			for len(a.results) == 0 && time.Now().Before(until) {
				time.Sleep(time.Millisecond)
			}
			s.Consume(ui.Services{})
			if !a.loading || a.page != original {
				t.Fatal("parked page consumed")
			}
			active.ProfileID = 1562
			wait(a)
			original = a.page
			s.Load(ui.Services{}, a, true)
			active.Generation++
			until = time.Now().Add(20 * time.Second)
			for a.Busy() && time.Now().Before(until) {
				s.Consume(ui.Services{})
				time.Sleep(time.Millisecond)
			}
			if a.Busy() || a.page != original {
				t.Fatal("generation mismatch replaced cached page")
			}
			active.Generation = 1
			large := s.OpenObject(15622, object, handle.Capabilities())
			large.limit = 3
			s.Load(ui.Services{}, large, false)
			wait(large)
			large.selectedRow, large.grid.Cells.Cursor = 2, "note"
			large.fill = mysqlDataFillState{Mode: "值", Text: "must-not-write156"}
			if err := s.fillSelectedData(large); err == nil || mysqlDataHasDraft(large) {
				t.Fatal("read-only grid staged mutation", err)
			}
			panel := s.inspectorPanel(large)
			s.inspector.LoadInfo(panel, nil, false)
			s.inspector.LoadCount(panel, nil)
			s.inspector.LoadChunk(panel, nil)
			until = time.Now().Add(20 * time.Second)
			for (panel.InfoLoading() || panel.CountLoading() || panel.ChunkLoading()) && time.Now().Before(until) {
				s.Consume(ui.Services{})
				time.Sleep(time.Millisecond)
			}
			if panel.Info() == nil || panel.Info().Engine != "InfluxDB" || panel.Count() == nil || *panel.Count() != 7 || panel.ChunkError() != "" || panel.ChunkNext() != 1024 {
				t.Fatal("native inspector", panel.InfoError(), panel.CountError(), panel.ChunkError())
			}
			defer i18n.SetLocaleFunc(nil)
			i18n.SetLocaleFunc(func() string { return "en" })
			fieldTester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.inspector.FieldView(c, panel) }, 330, 800)
			if !fieldTester.HasText("Description") || fieldTester.HasText("说明") || !fieldTester.HasText("note") {
				t.Fatalf("native field description or original name changed: %v", fieldTester.Texts())
			}
			tableTester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.inspector.TableView(c, panel) }, 330, 800)
			if !tableTester.HasText(locales.Text(panel.info.countObservation.ScopeHint)) || tableTester.HasText(locales.Text("服务器返回警告；计数可能不完整。")) || tableTester.HasText("Auto-increment value") {
				t.Fatalf("native count scope misrepresented: %v", tableTester.Texts())
			}
			sorted := s.OpenObject(15624, object, handle.Capabilities())
			sorted.limit = 3
			s.Load(ui.Services{}, sorted, false)
			wait(sorted)
			ruleTester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.mysqlDataRuleFields(c, sorted, sorted.page) }, 720, 400)
			if ruleTester.HasText("Add Condition") {
				t.Fatal("unsupported filter editor offered")
			}
			for _, action := range []string{"Add Sort", "Select Column", "time"} {
				if err := ruleTester.Click(action); err != nil {
					t.Fatal("native sort chooser", action, err)
				}
			}
			if len(sorted.sortDraft) != 1 || sorted.sortDraft[0].Column != "time" {
				t.Fatal("time ordering was not selectable")
			}
			s.applyMySQLDataRules(ui.Services{}, sorted)
			wait(sorted)
			if sorted.ruleError != "" || sorted.page.Rows[0][0].Text != "1677-09-21T00:12:43.145224194Z" {
				t.Fatal("native ascending grid order", sorted.ruleError, sorted.page.Rows[0][0])
			}
			i18n.SetLocaleFunc(nil)
			// File output is consumed only by its original document after activation.
			path := filepath.Join(fixture.Evidence, cfg.Name+"-grid156-all.csv")
			s.openDataExport(large)
			large.transfer.Scope = "all"
			large.transfer.Format = "CSV"
			large.transfer.ExportPath = path
			s.startDataExport(ui.Services{}, large)
			active.ProfileID = 999
			until = time.Now().Add(20 * time.Second)
			for len(large.transfer.Results) == 0 && time.Now().Before(until) {
				time.Sleep(time.Millisecond)
			}
			s.Consume(ui.Services{})
			if !large.transfer.Busy || large.transfer.Completed {
				t.Fatal("parked export consumed")
			}
			active.ProfileID = 1562
			wait(large)
			raw, e = os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			records, e := csv.NewReader(bytes.NewReader(raw)).ReadAll()
			if e != nil || len(records) != 8 || !large.transfer.Completed || large.transfer.Err != "" {
				t.Fatal("whole table export", e, large.transfer.Err)
			}
			s.closeDataTransfer(large)
			for _, format := range []string{"CSV", "TSV", "JSON"} {
				path = filepath.Join(fixture.Evidence, cfg.Name+"-grid156-page."+strings.ToLower(format))
				s.openDataExport(large)
				large.transfer.Format = format
				large.transfer.ExportPath = path
				large.transfer.Included = map[string]bool{"note": true}
				s.startDataExport(ui.Services{}, large)
				wait(large)
				raw, e = os.ReadFile(path)
				if e != nil || !bytes.Contains(raw, []byte(strings.Repeat("猫😀", 1200))) || !large.transfer.Completed {
					t.Fatal("original complete page export", format, e, large.transfer.Err)
				}
				s.closeDataTransfer(large)
			}
			typed := s.OpenObject(15623, handle.Namespace(cfg.Database).Object("table", "typed156"), handle.Capabilities())
			s.Load(ui.Services{}, typed, false)
			wait(typed)
			if len(typed.page.Rows) != 4 {
				t.Fatal("shared mixed-type grid omitted points")
			}
			for _, lang := range []string{"en", "zh-Hans"} {
				i18n.SetLocaleFunc(func() string { return lang })
				for _, size := range [][2]int{{1280, 800}, {720, 520}} {
					tester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, typed); s.Modals(c) }, size[0], size[1])
					tester.Frame()
					if !tester.HasText(locales.Text(s.runtimeFor(typed).ReadScopeHint)) {
						t.Fatal("native live-read notice missing")
					}
					path = filepath.Join(fixture.Evidence, fmt.Sprintf("grid156-%s-%s-%d.png", cfg.Name, lang, size[0]))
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
			// A stale original observation cannot replace a user's existing destination.
			bound := s.runtimeFor(large)
			_, e = bound.AdvancedLoader(context.Background(), 1562, cfg.Database, "grid156", contract.DataOptions{Object: object, Limit: 1})
			if e != nil {
				t.Fatal(e)
			}
			destination := filepath.Join(fixture.Evidence, cfg.Name+"-grid156-stale.csv")
			os.WriteFile(destination, []byte("original destination"), 0600)
			s.openDataExport(large)
			large.transfer.Format = "CSV"
			large.transfer.ExportPath = destination
			s.startDataExport(ui.Services{}, large)
			wait(large)
			raw, e = os.ReadFile(destination)
			if e != nil || string(raw) != "original destination" || large.transfer.Completed || large.nativeExportReceipt.JSON == "" {
				t.Fatal("stale export replaced original file", e, large.transfer.Err)
			}
			originalReceipt := large.nativeExportReceipt.JSON
			s.closeDataTransfer(large)
			s.Load(ui.Services{}, large, true)
			wait(large)
			if large.nativeExportReceipt.JSON != originalReceipt {
				t.Fatal("refresh erased original export failure")
			}
			s.openDataExport(large)
			large.transfer.Format = "CSV"
			large.transfer.Scope = "all"
			ready, release := make(chan struct{}), make(chan struct{})
			large.transfer.SaveDialog = func(mygo.SaveDialogOptions) (string, error) { close(ready); <-release; return destination, nil }
			s.startDataExport(ui.Services{}, large)
			select {
			case <-ready:
			case <-time.After(10 * time.Second):
				t.Fatal("original destination picker not reached")
			}
			s.stopDataTransfer(large)
			close(release)
			wait(large)
			raw, e = os.ReadFile(destination)
			if e != nil || string(raw) != "original destination" {
				t.Fatal("canceled export replaced original file", e)
			}
			report := map[string]any{"native_desktop": false, "qualified_object": object, "parked_page": true, "parked_export": true, "generation_preserves_cache": true, "complete_original_field": true, "whole_table_rows": 7, "mixed_type_rows": 4, "stale_destination_preserved": true, "canceled_destination_preserved": true, "original_export_failure": originalReceipt, "page": large.page, "mixed_page": typed.page}
			raw, e = json.MarshalIndent(report, "", "  ")
			if e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(filepath.Join(fixture.Evidence, cfg.Name+"-grid156-workspace.json"), raw, 0600); e != nil {
				t.Fatal(e)
			}
			s.Close(large)
			if large.page != nil || large.boundRuntime != nil || large.runtimeLease != nil {
				t.Fatal("closed grid retained native resources")
			}
		})
	}
}
