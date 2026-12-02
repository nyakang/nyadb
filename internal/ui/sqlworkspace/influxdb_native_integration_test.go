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
	"github.com/nyakang/nyadb/internal/services/influxdb"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

type influx154Case struct {
	Name, Secret, Database string
	Config                 connections.InfluxDBConfig
}
type influx154Fixture struct {
	Cases            []influx154Case
	Fault, FluxFault influx154Case
	Evidence         string
}

func influx154Native(t *testing.T) influx154Fixture {
	t.Helper()
	if os.Getenv("NYADB_INFLUXDB_IT") != "1" {
		t.Skip("owned native InfluxDB fixture required")
	}
	raw, e := os.ReadFile(os.Getenv("NYADB_INFLUXDB_FIXTURE"))
	if e != nil {
		t.Fatal("fixture unavailable")
	}
	var f influx154Fixture
	if json.Unmarshal(raw, &f) != nil || len(f.Cases) != 6 || f.Evidence == "" {
		t.Fatal("invalid fixture")
	}
	return f
}
func influx154Open(t *testing.T, c influx154Case, language string) *influxdb.Session {
	t.Helper()
	s, e := influxdb.OpenScopedSession(context.Background(), 154, c.Config, c.Secret, language)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func influx154State(current **influxdb.Session, active *bool, language string) *State {
	runtime := EngineRuntime(func(id int64) (contract.Session, error) {
		if id != 154 || *current == nil || !(*current).Alive() {
			return nil, contract.ErrRevoked
		}
		return *current, nil
	})
	return New(Dependencies{Runtime: func() Runtime { return runtime }, Connected: runtime.IsConnected, Active: func(*Document) bool { return *active }, QueryDialect: func(int64) string { return language }, Namespace: func(id int64, db string) contract.NamespaceRef {
		return contract.NamespaceRef{ProfileID: id, Catalog: db}
	}})
}
func influx154Wait(t *testing.T, s *State, done func() bool) {
	t.Helper()
	until := time.Now().Add(45 * time.Second)
	for !done() && time.Now().Before(until) {
		s.Consume()
		s.ConsumeDocuments(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	if !done() {
		t.Fatal("original workspace did not settle")
	}
}
func influx154Evidence(t *testing.T, f influx154Fixture, name string, v any) {
	t.Helper()
	raw, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.Evidence, name+".json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}

const influx154Flux = `from(bucket:"original152") |> range(start:0) |> filter(fn:(r)=>r._measurement=="cpu")`

func influx154Read(language string) string {
	if language == influxdb.Flux {
		return influx154Flux
	}
	return `SELECT * FROM "cpu" ORDER BY time`
}
func influx154Run(t *testing.T, s *State, d *Document, source string) {
	t.Helper()
	d.Editor.Buffer.Set(source)
	d.Editor.Select(0, 0)
	s.RunAll(nil, d)
	influx154Wait(t, s, func() bool { return !d.Loading() })
	if d.Error() != "" {
		t.Fatal(d.Error())
	}
}
func influx154Capture(t *testing.T, f influx154Fixture, s *State, d *Document, stage string) {
	t.Helper()
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	for _, language := range []string{"en", "zh-Hans"} {
		locale = language
		tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, d); s.Modals(c) }, 1280, 800)
		tt.Frame()
		if tt.HasText("EXPLAIN") || tt.HasText(locales.Text("格式化 SQL")) || tt.HasText("AI SQL") {
			t.Fatal("SQL-only controls on native dialect")
		}
		if tt.HasText(fmt.Sprintf(locales.Text("影响 %d 行"), 0)) {
			t.Fatal("fabricated native affected rows")
		}
		path := filepath.Join(f.Evidence, "workspace154-"+stage+"-"+language+".png")
		file, e := os.Create(path)
		if e != nil {
			t.Fatal(e)
		}
		e = png.Encode(file, tt.Image())
		file.Close()
		if e != nil {
			t.Fatal(e)
		}
		if e = tt.Click(locales.Text("原始执行回执")); e != nil {
			t.Fatal(e)
		}
		if s.nativeReceipt == nil || s.nativeReceipt.json != d.Result().NativeJSON {
			t.Fatal("original receipt substituted")
		}
		if e = tt.Click(locales.Text("关闭")); e != nil {
			t.Fatal(e)
		}
	}
}

func TestInfluxDBNativeWorkspaceQueriesFilesAndExports(t *testing.T) {
	f := influx154Native(t)
	for _, cfg := range f.Cases {
		languages := []string{influxdb.InfluxQL}
		if cfg.Config.Version == 2 {
			languages = append(languages, influxdb.Flux)
		}
		for _, language := range languages {
			t.Run(cfg.Name+"-"+language, func(t *testing.T) {
				current := influx154Open(t, cfg, language)
				active := true
				s := influx154State(&current, &active, language)
				defer s.CloseAll()
				db := cfg.Database
				if language == influxdb.Flux {
					db = cfg.Config.Database
				}
				source := "SHOW DATABASES;\nSELECT * FROM /^cpu(;ghost)?$/ ORDER BY time"
				expected := "\nSELECT * FROM /^cpu(;ghost)?$/ ORDER BY time"
				if language == influxdb.Flux {
					source = "// original script; 猫😀\n" + influx154Flux + ` |> filter(fn:(r)=>r.site =~ /original|sec;ond|second/)`
					expected = source
				}
				d := s.Open(15401, source, 154, db, false)
				s.Prepare(d)
				influx154Wait(t, s, func() bool { return !d.Preparing() })
				if d.Error() != "" {
					t.Fatal(d.Error())
				}
				d.Editor.Select(len(source), len(source))
				s.Run(nil, d)
				influx154Wait(t, s, func() bool { return !d.Loading() })
				if d.Error() != "" || d.Result() == nil || d.Result().Steps[0].SQL != expected || len(d.Result().Rows) == 0 {
					t.Fatal("native caret/script", d.Error())
				}
				query := *d.Result()
				selected := " \n" + influx154Read(language) + "\n "
				d.Editor.Buffer.Set("not selected\n" + selected)
				d.Editor.Select(len("not selected\n"), len("not selected\n"+selected))
				s.RunSelection(nil, d)
				influx154Wait(t, s, func() bool { return !d.Loading() })
				if d.Error() != "" || d.Result().Steps[0].SQL != selected {
					t.Fatal("selection bytes changed", d.Error())
				}
				selection := *d.Result()
				if language == influxdb.InfluxQL {
					influx154Run(t, s, d, `SELECT integer/2 FROM "cpu"; SELECT * FROM "cpu" GROUP BY site`)
					influx154Evidence(t, f, "workspace154-"+cfg.Name+"-grouped", *d.Result())
				}
				savedName, savedText := "", ""
				fileText := "-- original file; 猫\n" + influx154Read(language)
				if language == influxdb.Flux {
					fileText = "// original file; 猫\n" + influx154Read(language)
				}
				var archive bytes.Buffer
				s.SetPersistence(nil, Files{SavePath: func(name string) (string, error) { savedName = name; return name, nil }, Write: func(_ string, text string) error { savedText = text; return nil }, OpenPath: func() (string, error) { return "original." + language, nil }, OpenReader: func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(fileText)), nil }, WriteStream: func(_ string, write func(io.Writer) error) error { return write(&archive) }}, nil)
				d.Editor.Buffer.Set(influx154Read(language))
				d.Editor.Select(0, 0)
				s.Save(d, true, nil)
				influx154Wait(t, s, func() bool { return !d.saving })
				if !strings.HasSuffix(savedName, "."+language) || savedText != influx154Read(language) {
					t.Fatal("native saved file")
				}
				nativeSavedName := savedName
				s.RunFile(d)
				influx154Wait(t, s, func() bool { return !d.Loading() })
				if d.Error() != "" || d.Result().Steps[0].SQL != fileText || d.Editor.Buffer.String() != savedText {
					t.Fatal("original file", d.Error())
				}
				fileResult := *d.Result()
				s.RunExport(d)
				influx154Wait(t, s, func() bool { return !d.Loading() })
				if d.Error() != "" {
					t.Fatal("native export", d.Error())
				}
				export := *d.Result()
				z, e := zip.NewReader(bytes.NewReader(archive.Bytes()), int64(archive.Len()))
				if e != nil || len(z.File) != len(export.Sets)+2 {
					t.Fatal("all native sets and receipt not archived", e)
				}
				if e = os.WriteFile(filepath.Join(f.Evidence, "workspace154-"+cfg.Name+"-"+language+".zip"), archive.Bytes(), 0600); e != nil {
					t.Fatal(e)
				}
				original := d.Editor.Buffer.String()
				s.Format(d)
				s.Explain(d)
				s.OpenAI(d)
				if d.Editor.Buffer.String() != original || s.persistence.explainOpen || s.AIVisible() {
					t.Fatal("SQL tool rewrote native source")
				}
				empty := `SELECT * FROM "cpu" WHERE site = 'absent154'`
				if language == influxdb.Flux {
					empty = influx154Flux + ` |> filter(fn:(r)=>r.site=="absent154")`
				}
				influx154Run(t, s, d, empty)
				emptyResult := *d.Result()
				if len(emptyResult.Rows) != 0 || emptyResult.AffectedRows != -1 || strings.Contains(sqlResultSummary(d), "影响") {
					t.Fatal("empty native read is mutation")
				}
				if cfg.Name == "v1" || cfg.Name == "v2" && language == influxdb.Flux {
					influx154Capture(t, f, s, d, language+"-empty")
				}
				influx154Evidence(t, f, "workspace154-"+cfg.Name+"-"+language, map[string]any{"query": query, "selection": selection, "file": fileResult, "export": export, "empty": emptyResult, "saved_text": savedText, "saved_name": nativeSavedName})
				partial := `SELECT * FROM "cpu"; SELECT * FROM "cpu" WHERE missing()`
				if language == influxdb.Flux {
					partial = `from(bucket:"absent154") |> range(start:0)`
				}
				d.Editor.Buffer.Set(partial)
				s.RunAll(nil, d)
				influx154Wait(t, s, func() bool { return !d.Loading() })
				if d.Error() == "" || d.Result() == nil || d.Result().NativeJSON == "" {
					t.Fatal("native error lost")
				}
				if language == influxdb.InfluxQL && len(d.Result().Sets[0].Rows) != 2 {
					t.Fatal("partial success lost")
				}
				influx154Evidence(t, f, "workspace154-"+cfg.Name+"-"+language+"-error", *d.Result())
				archive.Reset()
				d.Editor.Select(0, d.Editor.Buffer.Len())
				s.RunExport(d)
				influx154Wait(t, s, func() bool { return !d.Loading() })
				if d.Error() == "" || d.Result() == nil {
					t.Fatal("partial export reported success")
				}
				if e = os.WriteFile(filepath.Join(f.Evidence, "workspace154-"+cfg.Name+"-"+language+"-error.zip"), archive.Bytes(), 0600); e != nil {
					t.Fatal(e)
				}
				influx154Evidence(t, f, "workspace154-"+cfg.Name+"-"+language+"-export-error", *d.Result())

				if cfg.Name == "v1" || cfg.Name == "v2" && language == influxdb.Flux {
					influx154Capture(t, f, s, d, language+"-error")
				}
				s.Close(d)
				if d.Editor != nil || d.result != nil || d.lease != nil {
					t.Fatal("closed document retained resources")
				}
			})
		}
	}
}

func influx154Poll(t *testing.T, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !done() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !done() {
		t.Fatal("native original request not acknowledged")
	}
}
func TestInfluxDBNativeWorkspaceOriginalWriteRecovery(t *testing.T) {
	f := influx154Native(t)
	for _, mode := range []string{"loss", "cancel", "disconnect", "file", "export", "close", "read-loss", "flux-loss", "flux-disconnect"} {
		t.Run(mode, func(t *testing.T) {
			language := influxdb.InfluxQL
			cfg := f.Fault
			db := "original152"
			if strings.HasPrefix(mode, "flux-") {
				language = influxdb.Flux
				cfg = f.FluxFault
			}
			if mode == "loss" {
				cfg.Config.Database = ""
				db = ""
			}
			current := influx154Open(t, cfg, language)
			active := true
			s := influx154State(&current, &active, language)
			defer s.CloseAll()
			query := `CREATE DATABASE "fault154_` + mode + `"`
			if mode == "read-loss" {
				query = `SELECT * FROM "cpu" WHERE site = 'fault154_read_loss'`
			}
			if language == influxdb.Flux {
				query = influx154Flux + ` |> set(key:"_measurement",value:"fault154_` + strings.ReplaceAll(mode, "-", "_") + `") |> to(bucket:"original152",org:"original org152")`
			}
			d := s.Open(15421, query, 154, db, false)
			s.Prepare(d)
			influx154Wait(t, s, func() bool { return !d.Preparing() })
			var archive bytes.Buffer
			s.SetPersistence(nil, Files{OpenPath: func() (string, error) { return "original", nil }, OpenReader: func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(query)), nil }, SavePath: func(string) (string, error) { return "original.zip", nil }, WriteStream: func(_ string, fn func(io.Writer) error) error { return fn(&archive) }}, nil)
			switch mode {
			case "file":
				s.RunFile(d)
			case "export":
				s.RunExport(d)
			default:
				s.RunAll(nil, d)
			}
			influx154Poll(t, func() bool {
				_, e := os.Stat(filepath.Join(f.Evidence, "forward-workspace-"+mode+".json"))
				return e == nil
			})
			if mode == "close" {
				s.Close(d)
				if d.Editor != nil || d.lease != nil {
					t.Fatal("terminal close retained original lease")
				}
				return
			}
			active = false
			if mode == "cancel" {
				s.RequestCancel(d)
			}
			if strings.Contains(mode, "disconnect") {
				s.DisconnectProfile(154)
				current.Close()
			}
			influx154Poll(t, func() bool { return len(d.results) == 1 })
			s.Consume()
			s.Recover(d)
			if !d.Loading() || d.Result() != nil {
				t.Fatal("parked completion consumed or recovery replayed")
			}
			d.Editor.Buffer.Set("unsent original text")
			active = true
			influx154Wait(t, s, func() bool { return !d.Loading() })
			if !d.NeedsRecovery() || d.Result() == nil {
				t.Fatal("loss did not require recovery", d.Error())
			}
			lost := *d.Result()
			if mode == "read-loss" {
				if lost.Recovery != nil {
					t.Fatal("read became unknown write")
				}
				influx154Evidence(t, f, "workspace154-"+mode, lost)
				return
			}
			if lost.Recovery == nil || d.queryRecovery == nil || lost.Steps[0].State != "uncertain" {
				t.Fatal("original uncertainty missing", d.Error())
			}
			if mode == "disconnect" || mode == "flux-disconnect" {
				influx154Capture(t, f, s, d, mode+"-uncertain")
			}
			current.Close()
			current = influx154Open(t, cfg, language)
			s.Recover(d)
			influx154Wait(t, s, func() bool { return !d.Preparing() })
			if d.NeedsRecovery() || d.Error() != "" || d.Editor.Buffer.String() != "unsent original text" || d.Result().NativeJSON != lost.NativeJSON {
				t.Fatal("original recovery lost evidence or replayed", d.Error())
			}
			if mode == "disconnect" || mode == "flux-disconnect" {
				influx154Capture(t, f, s, d, mode+"-recovered")
			}
			safeRead := influx154Read(language)
			if mode == "loss" {
				safeRead = "SHOW DATABASES"
			}
			influx154Run(t, s, d, safeRead)
			read := *d.Result()
			if read.Recovery == nil || !strings.Contains(sqlResultSummary(d), sqlOutcomeNotice(read)) {
				t.Fatal("safe read hid original uncertainty")
			}
			if !s.pinResult(d) || len(d.snapshots) != 1 {
				t.Fatal("original receipt snapshot failed")
			}
			snapshot := d.snapshots[0].Document
			if snapshot.Result().Recovery != read.Recovery || !strings.Contains(sqlResultSummary(snapshot), sqlOutcomeNotice(read)) {
				t.Fatal("snapshot hid original uncertainty")
			}
			influx154Evidence(t, f, "workspace154-"+mode+"-snapshot", *snapshot.Result())
			// Canceling an export picker must keep the previous original receipt visible.
			s.SetPersistence(nil, Files{SavePath: func(string) (string, error) { return "", nil }, WriteStream: func(string, func(io.Writer) error) error { t.Error("canceled picker wrote output"); return nil }}, nil)
			s.RunExport(d)
			influx154Wait(t, s, func() bool { return !d.Loading() })
			if d.Result() == nil || d.Result().NativeJSON != read.NativeJSON {
				t.Fatal("canceled export replaced receipt")
			}
			blocked := `CREATE DATABASE "must_not_replay154"`
			if language == influxdb.Flux {
				blocked = query
			}
			d.Editor.Buffer.Set(blocked)
			s.RunAll(nil, d)
			influx154Wait(t, s, func() bool { return !d.Loading() })
			if d.Error() == "" || d.Result() == nil || d.Result().Steps[0].State != "not_started" {
				t.Fatal("write replayed")
			}
			influx154Evidence(t, f, "workspace154-"+mode, map[string]any{"original": lost, "read": read, "blocked": *d.Result()})
		})
	}
}

func TestInfluxDBNativeWorkspaceConnectionScopeAndDelayedExport(t *testing.T) {
	f := influx154Native(t)
	for _, language := range []string{influxdb.InfluxQL, influxdb.Flux} {
		t.Run(language, func(t *testing.T) {
			cfg := f.Fault
			if language == influxdb.Flux {
				cfg = f.FluxFault
			}
			cfg.Config.Database = ""
			current := influx154Open(t, cfg, language)
			active := true
			s := influx154State(&current, &active, language)
			defer s.CloseAll()
			source := "SHOW DATABASES"
			if language == influxdb.Flux {
				source = influx154Flux
			}
			d := s.Open(15441, source, 154, "", false)
			s.Prepare(d)
			influx154Wait(t, s, func() bool { return !d.Preparing() })
			if d.Error() != "" || d.Namespace() != (contract.NamespaceRef{ProfileID: 154}) {
				t.Fatal("connection-level workspace chose database", d.Error())
			}
			opened, release := make(chan struct{}), make(chan struct{})
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			var archive bytes.Buffer
			s.SetPersistence(nil, Files{SavePath: func(string) (string, error) { close(opened); <-release; return "original.zip", nil }, WriteStream: func(path string, fn func(io.Writer) error) error {
				if path != "original.zip" {
					return fmt.Errorf("wrong original path")
				}
				return fn(&archive)
			}}, nil)
			s.RunExport(d)
			<-opened
			active = false
			d.Editor.Buffer.Set("unsent different text")
			s.SetPersistence(nil, Files{SavePath: func(string) (string, error) { return "foreign.zip", nil }, WriteStream: func(string, func(io.Writer) error) error { return fmt.Errorf("foreign export callback") }}, nil)
			close(release)
			influx154Poll(t, func() bool { return len(d.results) == 1 })
			s.Consume()
			if !d.Loading() || d.Result() != nil {
				t.Fatal("parked export consumed")
			}
			active = true
			influx154Wait(t, s, func() bool { return !d.Loading() })
			if d.Error() != "" || d.Result().Steps[0].SQL != source || d.Editor.Buffer.String() != "unsent different text" {
				t.Fatal("delayed export redirected", d.Error())
			}
			influx154Evidence(t, f, "workspace154-global-"+language, *d.Result())
			if e := os.WriteFile(filepath.Join(f.Evidence, "workspace154-global-"+language+".zip"), archive.Bytes(), 0600); e != nil {
				t.Fatal(e)
			}
		})
	}
}
