package sqlworkspace

import (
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
	"github.com/nyakang/nyadb/internal/services/influxdb3"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func influxWorkspaceWait(t *testing.T, s *State, done func() bool) {
	t.Helper()
	until := time.Now().Add(45 * time.Second)
	for !done() && time.Now().Before(until) {
		s.Consume()
		s.ConsumeDocuments(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	s.Consume()
	s.ConsumeDocuments(ui.Services{})
	if !done() {
		t.Fatal("original workspace did not settle")
	}
}
func influxWorkspaceEvidence(t *testing.T, name string, value any) {
	t.Helper()
	raw, e := json.MarshalIndent(value, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(os.Getenv("NYADB_INFLUX3_EVIDENCE"), name), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
func influxWorkspaceSession(t *testing.T, mode string) *influxdb3.Session {
	t.Helper()
	cfg := connections.InfluxDB3Config{Endpoint: os.Getenv("NYADB_INFLUX3_" + strings.ToUpper(mode) + "_ENDPOINT"), Database: "original146", Auth: "token"}
	token := os.Getenv("NYADB_INFLUX3_HTTP_TOKEN")
	if mode == "anonymous" {
		cfg.Auth = "none"
		token = ""
	}
	if mode == "tls" {
		cfg.CAFile = os.Getenv("NYADB_INFLUX3_CA")
		token = os.Getenv("NYADB_INFLUX3_TLS_TOKEN")
	}
	s, e := influxdb3.OpenScopedSession(context.Background(), 148, cfg, token)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func influxWorkspaceState(current **influxdb3.Session, active *bool) *State {
	r := EngineRuntime(func(id int64) (contract.Session, error) {
		if id != 148 || *current == nil || !(*current).Alive() {
			return nil, contract.ErrRevoked
		}
		return *current, nil
	})
	return New(Dependencies{Runtime: func() Runtime { return r }, Connected: r.IsConnected, Active: func(*Document) bool { return *active }, QueryDialect: func(int64) string { return "influxdb3" }, Namespace: func(id int64, db string) contract.NamespaceRef {
		return contract.NamespaceRef{ProfileID: id, Catalog: db, Schema: "iox"}
	}})
}

func TestInfluxDB3NativeWorkspaceQueriesFilesAndExports(t *testing.T) {
	if os.Getenv("NYADB_INFLUXDB3_IT") != "1" {
		t.Skip("owned native fixture required")
	}
	for _, mode := range []string{"http", "anonymous", "tls"} {
		t.Run(mode, func(t *testing.T) {
			current := influxWorkspaceSession(t, mode)
			active := true
			s := influxWorkspaceState(&current, &active)
			defer s.CloseAll()
			source := "SELECT 'unused; statement' AS unused;\nSELECT * FROM cpu ORDER BY time"
			d := s.Open(14801, source, 148, "original146", false)
			s.Prepare(d)
			influxWorkspaceWait(t, s, func() bool { return !d.Preparing() })
			if d.Error() != "" || d.Namespace().Schema != "iox" {
				t.Fatal(d.Error(), d.Namespace())
			}
			d.Editor.Select(len(source), len(source))
			s.Run(nil, d)
			influxWorkspaceWait(t, s, func() bool { return !d.Loading() })
			if d.Error() != "" || d.Result() == nil || len(d.Result().Rows) != 2 || d.Result().Steps[0].SQL != "SELECT * FROM cpu ORDER BY time" {
				t.Fatal("caret execution", d.Error())
			}
			query := *d.Result()
			// Selection must preserve semicolons inside string literals.
			selected := "SELECT '猫;😀' AS text, 18446744073709551615::BIGINT UNSIGNED AS big"
			d.Editor.Buffer.Set("SELECT 0;\n" + selected)
			d.Editor.Select(len("SELECT 0;\n"), len("SELECT 0;\n"+selected))
			s.Run(nil, d)
			influxWorkspaceWait(t, s, func() bool { return !d.Loading() })
			if d.Error() != "" || d.Result().Steps[0].SQL != selected {
				t.Fatal("selection", d.Error())
			}
			selection := *d.Result()
			// A second document carries a separate native database with the same table name.
			other := s.Open(14802, "SELECT * FROM cpu ORDER BY time", 148, "alternate147", false)
			s.Prepare(other)
			influxWorkspaceWait(t, s, func() bool { return !other.Preparing() })
			s.Run(nil, other)
			influxWorkspaceWait(t, s, func() bool { return !other.Loading() })
			if other.Error() != "" || len(other.Result().Rows) != 1 {
				t.Fatal("database isolation", other.Error())
			}
			alternate := *other.Result()
			s.Close(other)
			var savedText, savedName string
			var archive bytes.Buffer
			fileSQL := "-- original file; keep Unicode 猫\nSELECT * FROM cpu ORDER BY time"
			s.SetPersistence(nil, Files{SavePath: func(name string) (string, error) { savedName = name; return name, nil }, Write: func(_ string, text string) error { savedText = text; return nil }, OpenPath: func() (string, error) { return "original.sql", nil }, OpenReader: func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(fileSQL)), nil }, WriteStream: func(_ string, write func(io.Writer) error) error { return write(&archive) }}, nil)
			d.Editor.Buffer.Set("SELECT * FROM cpu ORDER BY time")
			d.Editor.Select(0, 0)
			s.Save(d, true, nil)
			influxWorkspaceWait(t, s, func() bool { return !d.saving })
			if !strings.HasSuffix(savedName, ".sql") || savedText != d.Editor.Buffer.String() {
				t.Fatal("file text changed")
			}
			s.RunFile(d)
			influxWorkspaceWait(t, s, func() bool { return !d.Loading() })
			if d.Error() != "" || d.Result().Steps[0].SQL != fileSQL || d.Editor.Buffer.String() != savedText {
				t.Fatal("file execution", d.Error())
			}
			file := *d.Result()
			s.RunExport(d)
			influxWorkspaceWait(t, s, func() bool { return !d.Loading() })
			if d.Error() != "" || archive.Len() == 0 {
				t.Fatal("query export", d.Error())
			}
			export := *d.Result()
			if e := os.WriteFile(filepath.Join(os.Getenv("NYADB_INFLUX3_EVIDENCE"), "native148-"+mode+".zip"), archive.Bytes(), 0600); e != nil {
				t.Fatal(e)
			}
			d.Editor.Buffer.Set("SELECT * FROM cpu WHERE false")
			s.Run(nil, d)
			influxWorkspaceWait(t, s, func() bool { return !d.Loading() })
			if d.Error() != "" || len(d.Result().Sets) != 2 || len(d.Result().Sets[0].Columns) != 0 || strings.Contains(sqlResultSummary(d), "影响") {
				t.Fatal("empty read presented as mutation", d.Error())
			}
			empty := *d.Result()
			if mode == "http" {
				influxWorkspaceCapture(t, s, d, "empty")
			}
			// Native EXPLAIN stays native data; it is not parsed as a MySQL plan.
			d.Editor.Buffer.Set("EXPLAIN SELECT * FROM cpu")
			s.Run(nil, d)
			influxWorkspaceWait(t, s, func() bool { return !d.Loading() })
			if d.Error() != "" || d.plan != nil || d.planError != "" || len(d.Result().Rows) == 0 {
				t.Fatal("native explain", d.Error(), d.planError)
			}
			explain := *d.Result()
			s.Format(d)
			if d.Editor.Buffer.String() != "EXPLAIN SELECT * FROM cpu" {
				t.Fatal("unverified SQL formatter changed source")
			}
			s.Explain(d)
			if s.persistence.explainOpen {
				t.Fatal("generic explain modal opened")
			}
			d.Editor.Buffer.Set("SELECT * FROM cpu ORDER BY time")
			s.Run(nil, d)
			influxWorkspaceWait(t, s, func() bool { return !d.Loading() })
			if d.Error() != "" {
				t.Fatal(d.Error())
			}
			if mode == "http" {
				influxWorkspaceCapture(t, s, d, "query")
			}
			influxWorkspaceEvidence(t, "native148-workspace-"+mode+".json", map[string]any{"query": query, "selection": selection, "alternate": alternate, "file": file, "export": export, "empty": empty, "explain": explain, "saved_text": savedText, "file_source": fileSQL, "selection_source": selected})
			s.Close(d)
			if d.Editor != nil || d.result != nil || d.lease != nil {
				t.Fatal("closed document retained resources")
			}
		})
	}
}
func influxWorkspaceCapture(t *testing.T, s *State, d *Document, stage string) {
	t.Helper()
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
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
			if tt.HasText("EXPLAIN") || tt.HasText(locales.Text("格式化 SQL")) {
				t.Fatal("unverified dialect controls shown")
			}
			if e := tt.Click(locales.Text("原始执行回执")); e != nil {
				t.Fatal(e)
			}
			if s.nativeReceipt == nil || s.nativeReceipt.json != d.Result().NativeJSON {
				t.Fatal("receipt differs")
			}
			if e := tt.Click(locales.Text("关闭")); e != nil {
				t.Fatal(e)
			}
			tt.Frame()
			affected := fmt.Sprintf(locales.Text("影响 %d 行"), 0)
			if tt.HasText(affected) || strings.Contains(sqlResultSummary(d), affected) {
				t.Fatal("read presented as mutation")
			}
			previous := d.showMessages
			d.showMessages = true
			tt.Frame()
			if tt.HasText(affected) {
				t.Fatal("read message reported mutation acknowledgement")
			}
			d.showMessages = previous
			tt.Frame()
			f, e := os.Create(filepath.Join(os.Getenv("NYADB_INFLUX3_EVIDENCE"), fmt.Sprintf("native148-%s-%s-%d.png", lang, stage, size[0])))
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

func TestInfluxDB3NativeWorkspaceParkedRecoveryAndFileBounds(t *testing.T) {
	if os.Getenv("NYADB_INFLUXDB3_IT") != "1" {
		t.Skip("owned native fixture required")
	}
	report := map[string]any{}
	for _, mode := range []string{"park", "error", "loss", "cancel", "disconnect", "file", "export"} {
		t.Run(mode, func(t *testing.T) {
			current := influxWorkspaceSession(t, "fault")
			active := true
			s := influxWorkspaceState(&current, &active)
			defer s.CloseAll()
			source := "SELECT * FROM cpu ORDER BY time /* fault148-" + mode + " */"
			if mode == "park" {
				source = "SELECT * FROM cpu ORDER BY time"
			}
			if mode == "error" {
				source = "SELECT * FROM missing148"
			}
			d := s.Open(14803, source, 148, "original146", false)
			s.Prepare(d)
			influxWorkspaceWait(t, s, func() bool { return !d.Preparing() })
			if d.Error() != "" {
				t.Fatal(d.Error())
			}
			s.SetPersistence(nil, Files{OpenPath: func() (string, error) { return "original.sql", nil }, OpenReader: func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(source)), nil }, SavePath: func(string) (string, error) { return "original.zip", nil }, WriteStream: func(_ string, write func(io.Writer) error) error { return write(io.Discard) }}, nil)
			switch mode {
			case "file":
				s.RunFile(d)
			case "export":
				s.RunExport(d)
			default:
				s.Run(nil, d)
			}
			active = false
			unsent := "SELECT 'must-not-replay148'"
			d.Editor.Buffer.Set(unsent)
			if mode != "park" && mode != "error" {
				until := time.Now().Add(30 * time.Second)
				for {
					if _, e := os.Stat(filepath.Join(os.Getenv("NYADB_INFLUX3_EVIDENCE"), "fault148-"+mode+".json")); e == nil {
						break
					}
					if time.Now().After(until) {
						t.Fatal("original native read missing")
					}
					time.Sleep(time.Millisecond)
				}
				if mode == "cancel" {
					s.RequestCancel(d)
				} else if mode != "loss" {
					s.DisconnectProfile(148)
				}
				if !d.Loading() {
					t.Fatal("original acknowledgement bypassed")
				}
			}
			until := time.Now().Add(30 * time.Second)
			for len(d.results) == 0 && time.Now().Before(until) {
				time.Sleep(time.Millisecond)
			}
			if len(d.results) != 1 {
				t.Fatal("original completion missing")
			}
			s.Consume()
			s.Recover(d)
			if !d.Loading() || d.Result() != nil {
				t.Fatal("parked completion consumed")
			}
			active = true
			influxWorkspaceWait(t, s, func() bool { return !d.Loading() })
			if d.Result() == nil || d.Result().NativeJSON == "" || d.Result().Steps[0].SQL != source || d.Editor.Buffer.String() != unsent {
				t.Fatal("original evidence lost", d.Error())
			}
			original := *d.Result()
			if mode == "park" || mode == "error" {
				if d.NeedsRecovery() || (mode == "error") != (d.Error() != "") {
					t.Fatal("healthy lease retired", d.Error())
				}
			} else {
				if !d.NeedsRecovery() || d.Result().Steps[0].State != "interrupted" {
					t.Fatal("interrupted read not retained", d.Error())
				}
				if mode == "disconnect" {
					influxWorkspaceCapture(t, s, d, "interrupted")
					current.Close()
					current = influxWorkspaceSession(t, "fault")
				}
				s.Recover(d)
				influxWorkspaceWait(t, s, func() bool { return !d.Preparing() })
				if d.NeedsRecovery() || d.Error() != "" || d.Result().NativeJSON != original.NativeJSON || d.Editor.Buffer.String() != unsent {
					t.Fatal("explicit recovery lost receipt", d.Error())
				}
				if mode == "disconnect" {
					influxWorkspaceCapture(t, s, d, "recovered")
				}
			}
			d.Editor.Buffer.Set("SELECT * FROM cpu ORDER BY time")
			s.Run(nil, d)
			influxWorkspaceWait(t, s, func() bool { return !d.Loading() })
			if d.Error() != "" || len(d.Result().Rows) != 2 {
				t.Fatal("new explicit read", d.Error())
			}
			fresh := *d.Result()
			// Rejected files must not send a prefix, poison the lease, or lose earlier results.
			if mode == "park" {
				for _, raw := range []string{strings.Repeat(" ", influxdb3.RequestLimit+1), string([]byte{255, 254})} {
					f := s.persistence.files
					f.OpenReader = func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(raw)), nil }
					s.SetPersistence(nil, f, nil)
					s.RunFile(d)
					influxWorkspaceWait(t, s, func() bool { return !d.Loading() })
					if d.Error() == "" || d.NeedsRecovery() || d.Result().NativeJSON != fresh.NativeJSON {
						t.Fatal("invalid file affected original lease", d.Error())
					}
				}
			}
			report[mode] = map[string]any{"original": original, "fresh": fresh, "source": source, "unsent": unsent}
		})
	}
	influxWorkspaceEvidence(t, "native148-lifecycle.json", report)
}
