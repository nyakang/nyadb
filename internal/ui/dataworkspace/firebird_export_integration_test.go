package dataworkspace

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"image/png"
	"io"
	"net"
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
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestFirebirdNativeSharedGridExportFilesReceiptsAndRecovery(t *testing.T) {
	f, c, provider := firebirdGridSetup(t)
	ctx := context.Background()
	current, e := provider.OpenManaged(ctx, 10310, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer func() { current.Close() }()
	active := Session{ProfileID: 10310, Generation: 1, Connected: true}
	var streamOverride func(context.Context, contract.DataExportRequest, func(contract.DataExportRecord) error) error
	s := New(Dependencies{Session: func() Session { return active }, RuntimeFor: func(int64) Runtime {
		r := contract.ComposeData(current)
		if streamOverride != nil {
			r.ExportStream = streamOverride
		}
		return r
	}})
	defer s.CloseAll()
	wait := func(done func() bool) {
		t.Helper()
		deadline := time.Now().Add(45 * time.Second)
		for !done() && time.Now().Before(deadline) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if !done() {
			t.Fatal("original grid exporter did not settle")
		}
	}
	d := s.OpenObject(10310, current.Namespace("").Object("table", "EXPORT103"), current.Capabilities())
	s.Load(ui.Services{}, d, false)
	wait(func() bool { return !d.loading })
	if d.err != "" {
		t.Fatal(d.err)
	}
	s.openDataExport(d)
	picker := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Modals(c) }, 1280, 800)
	picker.Frame()
	if e = picker.Click("CSV"); e != nil {
		t.Fatal(e)
	}
	picker.Frame()
	if !slices.Contains(picker.Texts(), "SQL") || slices.Contains(picker.Texts(), "Parquet") || !picker.HasText("TSV") || !picker.HasText("JSON") {
		t.Fatal("unverified export format visible", picker.Texts())
	}
	file, e := os.Create(filepath.Join(f.Directory, "firebird-export-formats.png"))
	if e != nil {
		t.Fatal(e)
	}
	e = png.Encode(file, picker.Image())
	file.Close()
	if e != nil {
		t.Fatal(e)
	}
	s.closeDataTransfer(d)
	for _, format := range []string{"CSV", "TSV", "JSON"} {
		s.openDataExport(d)
		d.transfer.Scope = "all"
		d.transfer.Format = format
		d.transfer.Options = mysqlDataSourceDefaults(format)
		d.transfer.ExportPath = filepath.Join(f.Directory, "grid-export103."+strings.ToLower(format))
		s.startDataExport(ui.Services{}, d)
		wait(func() bool { return !d.transfer.Busy })
		if !d.transfer.Completed || d.transfer.Err != "" {
			t.Fatal("native grid export", format, d.transfer.Err)
		}
		parsed := readFirebirdExportFile(t, d.transfer.ExportPath, format)
		wantBytes := make([]byte, 1<<20)
		for i := range wantBytes {
			wantBytes[i] = byte(i)
		}
		if len(parsed) != 3 || parsed[0]["RAW"] == nil || *parsed[0]["RAW"] != "0x"+hex.EncodeToString(wantBytes) || parsed[0]["TXT"] == nil || *parsed[0]["TXT"] != strings.Repeat("\x00猫😀'--", 8192) || parsed[0]["AMOUNT"] == nil || *parsed[0]["AMOUNT"] != "123456789012345678901234567890.12345678" || parsed[2]["RAW"] != nil {
			t.Fatal("saved complete values", format)
		}
		s.closeDataTransfer(d)
	}
	if !d.supportsExportFormat("SQL") {
		t.Fatal("native SQL format missing")
	}
	s.SetFiles(func(string) (string, error) { return filepath.Join(f.Directory, "grid-export103.jsonl"), nil }, func(path string, write func(io.Writer) error) error { return mysqlDataAtomicFile(ctx, path, write) })
	s.ExportJSONL(ui.Services{}, d)
	wait(func() bool { return !d.export.Busy })
	if d.edit.Err != "" {
		t.Fatal(d.edit.Err)
	}
	s.Close(d)
	d = s.OpenObject(10311, current.Namespace("").Object("table", "EXPORT_SELECTED103"), current.Capabilities())
	s.Load(ui.Services{}, d, false)
	wait(func() bool { return !d.loading })
	if d.err != "" || !d.page.Rows[0][1].Truncated {
		t.Fatal("selected native preview", d.err)
	}
	d.selectedRow = 0
	path := filepath.Join(f.Directory, "grid-selected103.json")
	for _, scope := range []string{"selection", "page"} {
		s.openDataExport(d)
		d.transfer.Scope = scope
		d.transfer.Format = "JSON"
		d.transfer.ExportPath = path
		s.startDataExport(ui.Services{}, d)
		wait(func() bool { return !d.transfer.Busy })
		if !d.transfer.Completed || d.transfer.Err != "" {
			t.Fatal("complete selected/page row", scope, d.transfer.Err)
		}
		parsed := readFirebirdExportFile(t, path, "JSON")
		if len(parsed) != 1 || parsed[0]["TXT"] == nil || *parsed[0]["TXT"] != strings.Repeat("猫😀", 1000) || parsed[0]["RAW"] == nil || *parsed[0]["RAW"] != "0x00ff80" {
			t.Fatal("selected complete bytes")
		}
		s.closeDataTransfer(d)
	}
	q, e := current.ReserveQuery(10310)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = q.Execute(ctx, c.Database, "UPDATE EXPORT_SELECTED103 SET TXT='changed'"); e != nil {
		t.Fatal(e)
	}
	q.Release()
	originalFile, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	s.openDataExport(d)
	d.transfer.Scope = "selection"
	d.transfer.Format = "JSON"
	d.transfer.ExportPath = path
	s.startDataExport(ui.Services{}, d)
	wait(func() bool { return !d.transfer.Busy })
	after, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(after, originalFile) || d.transfer.Completed || d.transfer.Err == "" {
		t.Fatal("selected changed fingerprint accepted", e)
	}
	s.Close(d)
	current.Close()
	var evidence []map[string]any
	for index, caseName := range []string{"final-loss", "cancel", "retired", "selected-final-loss", "selected-cancel", "selected-retired", "unkeyed-final-loss", "unkeyed-cancel", "unkeyed-retired"} {
		unkeyed := strings.HasPrefix(caseName, "unkeyed-")
		selected := strings.HasPrefix(caseName, "selected-") || unkeyed
		kind := strings.TrimPrefix(strings.TrimPrefix(caseName, "selected-"), "unkeyed-")
		table, expectedRows, field := "EXPORT103", 3, "ID"
		if unkeyed {
			table, expectedRows, field = "UNKEYED_UI105", 5, "LABEL"
		}
		relay := newFirebirdReplyRelay(t, net.JoinHostPort(c.Host, strconv.Itoa(c.Port)))
		cfg := c
		cfg.Port = relay.listener.Addr().(*net.TCPAddr).Port
		current, e = provider.OpenManaged(ctx, 10310, cfg, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
		if e != nil {
			relay.Close()
			t.Fatal(e)
		}
		active.Generation++
		active.ProfileID = 10310
		d = s.OpenObject(uint64(10320+index), current.Namespace("").Object("table", table), current.Capabilities())
		s.Load(ui.Services{}, d, false)
		wait(func() bool { return !d.loading })
		if d.err != "" {
			t.Fatal(d.err)
		}
		runtime := contract.ComposeData(current)
		s.Exporter = func(child context.Context, id int64, db, table string, o contract.DataOptions, fields []string, sink func([]contract.DataValue) error) error {
			count := 0
			return runtime.Exporter(child, id, db, table, o, fields, func(v []contract.DataValue) error {
				if e := sink(v); e != nil {
					return e
				}
				count++
				if count == expectedRows {
					relay.hold.Store(true)
				}
				return nil
			})
		}
		if selected {
			s.Exporter = nil
			streamOverride = func(child context.Context, request contract.DataExportRequest, sink func(contract.DataExportRecord) error) error {
				count := 0
				return runtime.ExportStream(child, request, func(record contract.DataExportRecord) error {
					if e := sink(record); e != nil {
						return e
					}
					count++
					if count == expectedRows {
						relay.hold.Store(true)
					}
					return nil
				})
			}
		}
		path = filepath.Join(t.TempDir(), "original.csv")
		before := []byte("original destination\n")
		if e = os.WriteFile(path, before, 0600); e != nil {
			t.Fatal(e)
		}
		s.openDataExport(d)
		d.transfer.Scope = "all"
		if selected {
			d.transfer.Scope = "page"
		}
		d.transfer.Format = "CSV"
		d.transfer.Step = 4
		d.transfer.ExportPath = path
		// Read only a small field while the actual final transaction reply is withheld.
		for name := range d.transfer.Included {
			d.transfer.Included[name] = name == field
		}
		s.startDataExport(ui.Services{}, d)
		select {
		case <-relay.held:
		case <-time.After(30 * time.Second):
			t.Fatal("actual final server reply not intercepted")
		}
		if kind == "cancel" {
			s.stopDataTransfer(d)
			if !d.transfer.Busy || !d.transfer.Canceling {
				t.Fatal("cancel stopped waiting for original executor")
			}
		}
		active.ProfileID = 10399
		relay.Close()
		deadline := time.Now().Add(30 * time.Second)
		for len(d.transfer.Results) == 0 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if !d.transfer.Busy || d.nativeExportReceipt.JSON != "" {
			t.Fatal("parked failure affected foreign profile")
		}
		if kind == "retired" {
			current.Close()
			replacement, e := provider.OpenManaged(ctx, 10310, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
			if e != nil {
				t.Fatal(e)
			}
			current = replacement
			active.Generation++
		}
		active.ProfileID = 10310
		wait(func() bool { return !d.transfer.Busy })
		after, e = os.ReadFile(path)
		if e != nil || !bytes.Equal(after, before) || d.transfer.Completed || d.transfer.Err == "" || d.nativeExportReceipt.JSON == "" {
			t.Fatal("final failure replaced destination", kind, e, d.transfer.Err)
		}
		left, e := filepath.Glob(filepath.Join(filepath.Dir(path), ".nyadb-export-*"))
		if e != nil || len(left) != 0 {
			t.Fatal("temporary export retained", e, left)
		}
		original := d.nativeExportReceipt.JSON
		var receipt struct {
			RowsEmitted      int
			Phase, Reason    string
			Complete         bool
			Finished, Closed any
		}
		if json.Unmarshal([]byte(original), &receipt) != nil || receipt.RowsEmitted != expectedRows || receipt.Complete || receipt.Finished == nil || receipt.Closed == nil {
			t.Fatal("original final failure receipt")
		}
		locale := "en"
		i18n.SetLocaleFunc(func() string { return locale })
		tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, d); s.Modals(c) }, 1280, 800)
		for _, lang := range []string{"en", "zh-Hans"} {
			locale = lang
			tt.SetLocale(lang)
			tt.Frame()
			expectedMessage := dataExportFailureText(receipt.Reason)
			if kind == "retired" {
				expectedMessage = locales.Text("原数据库会话已失效，请关闭向导后重新打开")
			}
			if !tt.HasText(expectedMessage) {
				t.Fatal("localized failure missing", tt.Texts())
			}
			if lang == "en" && slices.Contains(tt.Texts(), "原数据库会话已失效，请关闭向导后重新打开") {
				t.Fatal("retired export error retained the previous language")
			}
			if e = tt.Click(locales.Text("复制完整导出失败回执")); e != nil {
				t.Fatal(e)
			}
			if tt.Clipboard() != original {
				t.Fatal("clipboard changed original receipt")
			}
			file, e := os.Create(filepath.Join(f.Directory, lang+"-firebird-export-"+caseName+".png"))
			if e != nil {
				t.Fatal(e)
			}
			e = png.Encode(file, tt.Image())
			file.Close()
			if e != nil {
				t.Fatal(e)
			}
		}
		receiptPath := filepath.Join(f.Directory, "grid-export-receipt-"+caseName+".json")
		d.transfer.SaveDialog = func(mygo.SaveDialogOptions) (string, error) { return receiptPath, nil }
		if e = tt.Click(locales.Text("导出完整导出失败回执")); e != nil {
			t.Fatal(e)
		}
		wait(func() bool { return d.transfer.ReceiptExport.Results == nil })
		saved, e := os.ReadFile(receiptPath)
		if e != nil || string(saved) != original {
			t.Fatal("receipt export changed original", e)
		}
		i18n.SetLocaleFunc(nil)
		current.Close()
		replacement, e := provider.OpenManaged(ctx, 10310, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
		if e != nil {
			t.Fatal(e)
		}
		current = replacement
		active.Generation++
		s.Exporter = nil
		streamOverride = nil
		s.closeDataTransfer(d)
		s.Load(ui.Services{}, d, true)
		if d.err == "" || d.nativeExportReceipt.JSON != original {
			t.Fatal("retired document silently rebound")
		}
		recovered := s.OpenObject(uint64(10330+index), current.Namespace("").Object("table", table), current.Capabilities())
		s.Load(ui.Services{}, recovered, false)
		wait(func() bool { return !recovered.loading })
		if recovered.err != "" || d.nativeExportReceipt.JSON != original {
			t.Fatal("new read changed original receipt", recovered.err)
		}
		s.openDataExport(recovered)
		recovered.transfer.Scope = "all"
		recovered.transfer.Format = "CSV"
		recovered.transfer.ExportPath = path
		s.startDataExport(ui.Services{}, recovered)
		wait(func() bool { return !recovered.transfer.Busy })
		if !recovered.transfer.Completed || recovered.transfer.Err != "" || d.nativeExportReceipt.JSON != original {
			t.Fatal("explicit fresh document export failed", recovered.transfer.Err)
		}
		s.Close(recovered)

		evidence = append(evidence, map[string]any{"case": caseName, "final_rows": expectedRows, "original_file_preserved": true, "parked_original_failure": true, "copy_export_exact": true, "explicit_recovery_no_replay": true, "native_desktop": false})
		s.Close(d)
		if d.nativeExportReceipt.JSON != "" {
			t.Fatal("closed receipt retained")
		}
		current.Close()
	}
	raw, _ := json.MarshalIndent(evidence, "", "  ")
	if e = os.WriteFile(filepath.Join(f.Directory, "grid-export103.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}

// Decode saved files independently of the application's bounded import editor.
func readFirebirdExportFile(t *testing.T, path, format string) []map[string]*string {
	t.Helper()
	file, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer file.Close()
	var rows []map[string]*string
	if format == "JSON" {
		if e = json.NewDecoder(file).Decode(&rows); e != nil {
			t.Fatal(e)
		}
		return rows
	}
	reader := csv.NewReader(file)
	if format == "TSV" {
		reader.Comma = '\t'
	}
	fields, e := reader.Read()
	if e != nil {
		t.Fatal(e)
	}
	for {
		line, e := reader.Read()
		if e == io.EOF {
			break
		}
		if e != nil {
			t.Fatal(e)
		}
		row := map[string]*string{}
		for i, name := range fields {
			v := line[i]
			if v == `\N` {
				row[name] = nil
			} else {
				row[name] = &v
			}
		}
		rows = append(rows, row)
	}
	return rows
}
