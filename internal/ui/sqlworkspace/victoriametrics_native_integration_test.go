package sqlworkspace

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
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

func TestVictoriaMetricsNativeWorkspaceExpressionFilesReceiptsAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_VICTORIAMETRICS_IT") != "1" {
		t.Skip("owned native fixture required")
	}
	ctx := context.Background()
	dir := os.Getenv("NYADB_VM_EVIDENCE")
	secret := os.Getenv("NYADB_VM_PASSWORD")
	cfg := connections.VictoriaMetricsConfig{Endpoint: os.Getenv("NYADB_VM_FAULT_ENDPOINT"), Auth: "basic", Username: "fixture"}
	open := func() *victoriametrics.Session {
		t.Helper()
		s, e := victoriametrics.OpenScopedSession(ctx, 141, cfg, secret)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	current := open()
	active := true
	runtime := EngineRuntime(func(id int64) (contract.Session, error) {
		if id != 141 || current == nil || !current.Alive() {
			return nil, contract.ErrRevoked
		}
		return current, nil
	})
	s := New(Dependencies{Runtime: func() Runtime { return runtime }, Connected: runtime.IsConnected, Active: func(*Document) bool { return active }, QueryDialect: func(int64) string { return "victoriametrics" }, Namespace: func(id int64, _ string) contract.NamespaceRef { return contract.NamespaceRef{ProfileID: id} }, StatementAtCaret: func(int64, string, int) string { t.Fatal("MetricsQL sent to SQL statement dispatch"); return "" }})
	defer s.CloseAll()
	source := "# complete expression; keep this comment\nWITH (\n x = native138_metric\n)\nx"
	d := s.Open(14101, source, 141, "metrics", false)
	wait := func(done func() bool) {
		t.Helper()
		until := time.Now().Add(30 * time.Second)
		for !done() && time.Now().Before(until) {
			s.Consume()
			s.ConsumeDocuments(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume()
		s.ConsumeDocuments(ui.Services{})
		if !done() {
			t.Fatal("original workspace did not settle", d.Error())
		}
	}
	s.Prepare(d)
	wait(func() bool { return !d.Preparing() })
	if !d.metricsQL() || d.Error() != "" || s.statementAtCaret(d) != source {
		t.Fatal("dialect dispatch lost expression", d.Error())
	}
	s.Format(d)
	if d.Editor.Buffer.String() != source {
		t.Fatal("SQL formatting altered MetricsQL")
	}
	s.Explain(d)
	if s.persistence.explainOpen {
		t.Fatal("SQL explain enabled")
	}
	s.Run(nil, d)
	wait(func() bool { return !d.Loading() })
	if d.Error() != "" || d.Result() == nil || len(d.Result().Sets) != 2 || len(d.Result().Sets[0].Rows) != 2 || d.Result().Steps[0].SQL != source {
		t.Fatal(d.Error())
	}
	original := d.Result().NativeJSON
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	capture := func(stage string) {
		t.Helper()
		for _, lang := range []string{"en", "zh-Hans"} {
			locale = lang
			for _, size := range [][2]int{{1280, 800}, {720, 520}} {
				tt := ui.NewTester(func(c *ui.Context) {
					theme.Apply(c)
					s.Consume()
					s.ConsumeDocuments(c.Services())
					s.View(c, d)
					s.Modals(c)
				}, size[0], size[1])
				tt.Frame()
				if tt.HasText("EXPLAIN") || tt.HasText("格式化 SQL") || tt.HasText("AI SQL") {
					t.Fatal("SQL controls on MetricsQL")
				}
				if e := tt.Click(locales.Text("原始执行回执")); e != nil {
					t.Fatal(e)
				}
				if s.nativeReceipt == nil || s.nativeReceipt.json != d.Result().NativeJSON {
					t.Fatal("original receipt replaced")
				}
				if e := tt.Click(locales.Text("关闭")); e != nil {
					t.Fatal(e)
				}
				tt.Frame()
				if d.NeedsRecovery() && (tt.HasText(locales.Text("影响 0 行")) || strings.Contains(sqlResultSummary(d), locales.Text("影响 0 行"))) {
					t.Fatal("read interruption displayed as mutation acknowledgement")
				}
				f, e := os.Create(filepath.Join(dir, fmt.Sprintf("native141-%s-%s-%d.png", lang, stage, size[0])))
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
	capture("query")
	// Selection overrides the whole native expression, without an SQL split.
	d.Editor.Buffer.Set("native138_metric\n42")
	d.Editor.Select(len("native138_metric\n"), len("native138_metric\n42"))
	s.Run(nil, d)
	wait(func() bool { return !d.Loading() })
	if d.Error() != "" || d.Result().Steps[0].SQL != "42" || d.Result().Sets[0].Rows[0][1].Text != "42" {
		t.Fatal("selection was rewritten", d.Error())
	}
	d.Editor.Buffer.Set("native138_metric[1h]")
	d.Editor.Select(0, 0)
	var savedName, savedText string
	var archive bytes.Buffer
	s.SetPersistence(nil, Files{SavePath: func(name string) (string, error) { savedName = name; return name, nil }, Write: func(_ string, text string) error { savedText = text; return nil }, OpenPath: func() (string, error) { return "input.metricsql", nil }, OpenReader: func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("native138_metric[1h]")), nil
	}, WriteStream: func(_ string, write func(io.Writer) error) error { return write(&archive) }}, nil)
	s.Save(d, true, nil)
	wait(func() bool { return !d.saving })
	if !strings.HasSuffix(savedName, ".metricsql") || savedText != d.Editor.Buffer.String() {
		t.Fatal("native query file changed", savedName)
	}
	s.RunFile(d)
	wait(func() bool { return !d.Loading() })
	if d.Error() != "" || len(d.Result().Sets[0].Rows) != 3 || d.Editor.Buffer.String() != savedText {
		t.Fatal("native file execution changed text", d.Error())
	}
	s.RunExport(d)
	wait(func() bool { return !d.Loading() })
	if d.Error() != "" || archive.Len() == 0 {
		t.Fatal("native result export", d.Error())
	}
	z, e := zip.NewReader(bytes.NewReader(archive.Bytes()), int64(archive.Len()))
	if e != nil || len(z.File) != 3 {
		t.Fatal(e)
	}
	for i, entry := range z.File[:2] {
		reader, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		decoder := json.NewDecoder(reader)
		var header struct {
			Columns []contract.Column `json:"columns"`
		}
		if err = decoder.Decode(&header); err != nil || len(header.Columns) != len(d.Result().Sets[i].Columns) {
			t.Fatal("missing original export headers", err)
		}
		for _, expected := range d.Result().Sets[i].Rows {
			var row []contract.Cell
			if err = decoder.Decode(&row); err != nil {
				t.Fatal(err)
			}
			want, _ := json.Marshal(expected)
			got, _ := json.Marshal(row)
			if !bytes.Equal(want, got) {
				t.Fatal("export changed original typed samples or receipt")
			}
		}
		var extra any
		if err = decoder.Decode(&extra); err != io.EOF {
			t.Fatal("extra export data", err)
		}
		reader.Close()
	}
	if e = os.WriteFile(filepath.Join(dir, "native141-query.zip"), archive.Bytes(), 0600); e != nil {
		t.Fatal(e)
	}
	d.Editor.Buffer.Set("label_set(native138_metric,\"fault\",\"fault141-disconnect\")")
	d.Editor.Select(0, 0)
	s.Run(nil, d)
	until := time.Now().Add(15 * time.Second)
	for {
		if _, e := os.Stat(filepath.Join(dir, "fault141-disconnect.json")); e == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal("native workspace read not observed")
		}
		time.Sleep(time.Millisecond)
	}
	unsent := "label_set(native138_metric,\"unsent\",\"must-not-replay141\")"
	d.Editor.Buffer.Set(unsent)
	active = false
	s.DisconnectProfile(141)
	if !d.Loading() || !d.NeedsRecovery() || !d.CancelRequested() {
		t.Fatal("disconnect bypassed original acknowledgement")
	}
	current.Close()
	current = open()
	until = time.Now().Add(10 * time.Second)
	for len(d.results) == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if len(d.results) != 1 {
		t.Fatal("original completion not buffered")
	}
	s.Consume()
	s.Recover(d)
	if !d.Loading() || d.Result() != nil {
		t.Fatal("parked completion consumed or recovery replayed")
	}
	active = true
	wait(func() bool { return !d.Loading() })
	if d.Result() == nil || d.Result().Recovery != nil || d.ProfileID() != 0 || d.RecoveryProfile() != 141 || d.Editor.Buffer.String() != unsent || d.Result().Steps[0].State != "interrupted" {
		t.Fatal("original read evidence lost", d.Error())
	}
	interrupted := d.Result().NativeJSON
	capture("interrupted")
	s.Recover(d)
	wait(func() bool { return !d.Preparing() })
	if d.NeedsRecovery() || d.Error() != "" || d.Result().NativeJSON != interrupted || d.Editor.Buffer.String() != unsent {
		t.Fatal("recovery replayed query or lost receipt", d.Error())
	}
	capture("recovered")
	d.Editor.Buffer.Set("native138_metric[1h]")
	s.Run(nil, d)
	wait(func() bool { return !d.Loading() })
	if d.Error() != "" || len(d.Result().Sets[0].Rows) != 3 {
		t.Fatal(d.Error())
	}
	capture("read")
	final := d.Result().NativeJSON
	s.Close(d)
	if d.Editor != nil || d.result != nil || d.lease != nil {
		t.Fatal("closed document retained caches")
	}
	report := map[string]any{"native_desktop": false, "whole_metricsql_expression": true, "selection_preserved": true, "native_file_save_execute": true, "query_zip_export": true, "parked_completion_preserved": true, "explicit_recovery_no_replay": true, "close_releases_caches": true, "original": json.RawMessage(original), "interrupted": json.RawMessage(interrupted), "after_read": json.RawMessage(final)}
	raw, e := json.MarshalIndent(report, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "native141-workspace.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
