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
	"github.com/nyakang/nyadb/internal/services/victoriametrics"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestVictoriaMetricsNativeDataExportFilesAndOriginalDestinations(t *testing.T) {
	if os.Getenv("NYADB_VICTORIAMETRICS_IT") != "1" {
		t.Skip("owned native fixture required")
	}
	dir := os.Getenv("NYADB_VM_EVIDENCE")
	handle, err := victoriametrics.OpenScopedSession(context.Background(), 1432, connections.VictoriaMetricsConfig{Endpoint: os.Getenv("NYADB_VM_ENDPOINT"), Auth: "basic", Username: "fixture"}, os.Getenv("NYADB_VM_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	active := Session{ProfileID: 1432, Generation: 1, Connected: true}
	runtime := contract.ComposeData(handle)
	s := New(Dependencies{NamespaceLabel: func(contract.NamespaceRef) string { return "metrics" }, Session: func() Session { return active }, SessionFor: func(int64) Session { return active }, RuntimeFor: func(int64) Runtime { return runtime }})
	defer s.CloseAll()
	wait := func(d *Document) {
		t.Helper()
		until := time.Now().Add(30 * time.Second)
		for d.Busy() && time.Now().Before(until) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		if d.Busy() || d.err != "" {
			t.Fatal("native export did not settle", d.err)
		}
	}
	object := handle.Namespace("").Object("metric", "native139_medium")
	d := s.OpenObject(14320, object, handle.Capabilities())
	d.limit = 2
	s.Load(ui.Services{}, d, false)
	wait(d)
	full := filepath.Join(dir, "native143-ui-window.csv")
	s.openDataExport(d)
	d.transfer.Scope = "all"
	d.transfer.Format = "CSV"
	d.transfer.ExportPath = full
	s.startDataExport(ui.Services{}, d)
	active.ProfileID = 999
	until := time.Now().Add(30 * time.Second)
	for len(d.transfer.Results) == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if len(d.transfer.Results) == 0 {
		t.Fatal("original export did not finish while parked")
	}
	s.Consume(ui.Services{})
	if !d.transfer.Busy || d.transfer.Completed {
		t.Fatal("parked export consumed by foreign profile")
	}
	active.ProfileID = 1432
	wait(d)
	if !d.transfer.Completed || d.transfer.Err != "" {
		t.Fatal("full window export", d.transfer.Err)
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
	if err != nil || len(rows) != 20002 {
		t.Fatal("full export stopped at page", len(rows), err)
	}
	s.closeDataTransfer(d)
	large := s.OpenObject(14321, handle.Namespace("").Object("metric", "native142_large"), handle.Capabilities())
	s.Load(ui.Services{}, large, false)
	wait(large)
	for _, format := range []string{"CSV", "TSV", "JSON"} {
		path := filepath.Join(dir, "native143-ui-page."+strings.ToLower(format))
		s.openDataExport(large)
		large.transfer.Format = format
		large.transfer.ExportPath = path
		large.transfer.Included = map[string]bool{"long_label": true}
		s.startDataExport(ui.Services{}, large)
		wait(large)
		if !large.transfer.Completed || large.transfer.Err != "" {
			t.Fatal(format, large.transfer.Err)
		}
		raw, err = os.ReadFile(path)
		if err != nil || !bytes.Contains(raw, []byte(strings.Repeat("猫😀", 1100))) {
			t.Fatal("page original suffix lost", format, err)
		}
		s.closeDataTransfer(large)
	}
	selected := filepath.Join(dir, "native143-ui-selection.csv")
	s.openDataExport(large)
	large.selectedRow = 0
	large.transfer.Scope = "selection"
	large.transfer.Format = "CSV"
	large.transfer.ExportPath = selected
	large.transfer.Included = map[string]bool{"long_label": true}
	s.startDataExport(ui.Services{}, large)
	wait(large)
	raw, err = os.ReadFile(selected)
	if err != nil || !bytes.Contains(raw, []byte(strings.Repeat("猫😀", 1100))) || !large.transfer.Completed {
		t.Fatal("selection incomplete", err, large.transfer.Err)
	}
	s.closeDataTransfer(large)
	// Preserve cached UI rows while superseding their owning native observation.
	bound := s.runtimeFor(large)
	if _, err = bound.AdvancedLoader(context.Background(), large.profileID, large.database, large.table, contract.DataOptions{Object: large.object, Limit: 1}); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(dir, "native143-ui-stale.csv")
	if err = os.WriteFile(destination, []byte("original destination"), 0600); err != nil {
		t.Fatal(err)
	}
	s.openDataExport(large)
	large.transfer.ExportPath = destination
	large.transfer.Format = "CSV"
	s.startDataExport(ui.Services{}, large)
	wait(large)
	raw, err = os.ReadFile(destination)
	if err != nil || string(raw) != "original destination" || large.transfer.Completed || large.transfer.ExportFailureJSON == "" || large.nativeExportReceipt.JSON == "" {
		t.Fatal("stale export replaced destination or lost receipt", err, large.transfer.Err)
	}
	originalFailure := large.nativeExportReceipt.JSON
	defer i18n.SetLocaleFunc(nil)
	for _, lang := range []string{"en", "zh-Hans"} {
		i18n.SetLocaleFunc(func() string { return lang })
		for _, size := range [][2]int{{1280, 800}, {720, 520}} {
			tester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, large); s.Modals(c) }, size[0], size[1])
			tester.Frame()
			if !tester.HasText(locales.Text(bound.ExportScopeHint)) {
				t.Fatal("missing export window explanation")
			}
			path := filepath.Join(dir, fmt.Sprintf("native143-export-%s-%d.png", lang, size[0]))
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, tester.Image())
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	s.closeDataTransfer(large)
	s.Load(ui.Services{}, large, true)
	wait(large)
	if large.nativeExportReceipt.JSON != originalFailure {
		t.Fatal("refresh erased original export receipt")
	}
	// A canceled destination picker never replaces an existing file.
	s.openDataExport(large)
	large.transfer.Format = "CSV"
	large.transfer.Scope = "all"
	ready, release := make(chan struct{}), make(chan struct{})
	large.transfer.SaveDialog = func(_ mygo.SaveDialogOptions) (string, error) { close(ready); <-release; return destination, nil }
	s.startDataExport(ui.Services{}, large)
	select {
	case <-ready:
	case <-time.After(10 * time.Second):
		t.Fatal("picker not reached")
	}
	s.stopDataTransfer(large)
	close(release)
	wait(large)
	raw, err = os.ReadFile(destination)
	if err != nil || string(raw) != "original destination" {
		t.Fatal("cancel replaced destination", err)
	}
	evidence := map[string]any{"parked_export_retained": true, "window_rows": 20001, "page_formats": []string{"CSV", "TSV", "JSON"}, "selection_original_values": true, "stale_destination_preserved": true, "cancel_destination_preserved": true, "failed_receipt_retained": true, "native_desktop": false}
	raw, err = json.MarshalIndent(evidence, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "native143-ui.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
