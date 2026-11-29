package dataworkspace

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
	"github.com/nyakang/nyadb/internal/services/firebird"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

type firebirdGridFixture struct {
	Archive, SHA256, Version, Directory, Host, Database string
	Port                                                int
}

func firebirdGridSetup(t *testing.T) (firebirdGridFixture, connections.FirebirdManagedConfig, firebird.Provider) {
	t.Helper()
	if os.Getenv("NYADB_FIREBIRD_IT") != "1" {
		t.Skip("requires owned real Firebird fixture")
	}
	var fixture firebirdGridFixture
	raw, e := os.ReadFile(os.Getenv("NYADB_FIREBIRD_FIXTURE"))
	if e != nil || json.Unmarshal(raw, &fixture) != nil {
		t.Fatal("missing fixture", e)
	}
	store, e := driverstore.New(filepath.Join(t.TempDir(), "drivers"))
	if e != nil {
		t.Fatal(e)
	}
	archive, e := os.Open(fixture.Archive)
	if e != nil {
		t.Fatal(e)
	}
	defer archive.Close()
	if _, e = store.Install(context.Background(), archive, fixture.SHA256); e != nil {
		t.Fatal(e)
	}
	started := func(pid int) error {
		stat, e := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if e != nil {
			return e
		}
		fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
		if len(fields) < 20 {
			return fmt.Errorf("missing process identity")
		}
		record, _ := json.Marshal(map[string]any{"pid": pid, "start_ticks": fields[19]})
		f, e := os.OpenFile(filepath.Join(fixture.Directory, "processes.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		defer f.Close()
		_, e = f.Write(append(record, '\n'))
		return e
	}
	cfg := connections.FirebirdManagedConfig{Host: fixture.Host, Port: fixture.Port, Database: fixture.Database, Username: "SYSDBA", DriverVersion: fixture.Version, DriverSHA256: fixture.SHA256, ConnectTimeoutSeconds: 20, MaxConnections: 4, MetadataReserve: 1, PoolWaitMillis: 3000}
	// Instrumented package/JRE validation precedes process startup. Database
	// execution, pool waiting and cancellation retain their existing deadlines.
	if os.Getenv("NYADB_FIREBIRD_RACE") == "1" {
		cfg.ConnectTimeoutSeconds = 120
	}
	var receiptMu sync.Mutex
	provider := firebird.Provider{Store: store, Started: started, Observe: func(method string, r agentbridge.Receipt) {
		if r.RemoteError == nil || r.RemoteError.Category != "resource" {
			return
		}
		// This owned fixture retains original resource diagnostics to explain
		// native runtime retirement; strip the fixture secret before storage.
		raw, e := json.Marshal(map[string]any{"method": method, "receipt": r, "original": json.RawMessage(r.OriginalResponse())})
		if e != nil {
			t.Errorf("encode resource receipt: %v", e)
			return
		}
		raw = []byte(strings.ReplaceAll(string(raw), os.Getenv("NYADB_FIREBIRD_PASSWORD"), "[redacted]"))
		receiptMu.Lock()
		defer receiptMu.Unlock()
		file, e := os.OpenFile(filepath.Join(fixture.Directory, "grid-resource-receipts.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			t.Errorf("retain resource receipt: %v", e)
			return
		}
		defer file.Close()
		if _, e = file.Write(append(raw, '\n')); e != nil {
			t.Errorf("retain resource receipt: %v", e)
		}
	}}
	return fixture, cfg, provider
}

func TestFirebirdNativeSharedGridOriginalReadsParkingAndRecovery(t *testing.T) {
	fixture, cfg, provider := firebirdGridSetup(t)
	current, e := provider.OpenManaged(context.Background(), 10102, cfg, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer func() { current.Close() }()
	active := Session{ProfileID: 10102, Generation: 1, Connected: true}
	s := New(Dependencies{Session: func() Session { return active }, SessionFor: func(id int64) Session {
		return Session{ProfileID: id, Generation: active.Generation, Connected: id == 10102 && current.Alive()}
	}, RuntimeFor: func(id int64) Runtime {
		if id != 10102 {
			return Runtime{}
		}
		return contract.ComposeData(current)
	}, Inspector: InspectorDependencies{Session: func() Session { return active }, InfoLoader: func() InfoLoader { return current.DataReads().TableInfo }, CountLoader: func() CountLoader { return current.DataReads().Count }, ChunkLoader: func() ChunkLoader { return current.DataReads().Chunk }, Profile: func(id int64) (connections.Profile, bool) {
		return connections.Profile{ID: 10102, Name: "Firebird", Database: fixture.Database}, id == 10102
	}}})
	defer s.CloseAll()
	object := current.Namespace("").Object("table", "NativeTypes99")
	d := s.OpenObject(1, object, current.Capabilities())
	d.limit = 2
	wait := func(done func() bool) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for !done() && time.Now().Before(deadline) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if !done() {
			t.Fatal("original Firebird shared workspace did not settle")
		}
	}
	s.Load(ui.Services{}, d, false)
	wait(func() bool { return !d.loading })
	if d.err != "" || d.page == nil || len(d.page.Rows) != 2 || !d.page.HasMore || d.page.Rows[0][0].Text != "2" || !d.capabilities.EditableTables || !mysqlDataCanEdit(d, 0, 2) {
		t.Fatal("shared original typed grid", d.err)
	}
	panel := s.inspectorPanel(d)
	s.inspector.LoadInfo(panel, nil, false)
	s.inspector.LoadCount(panel, nil)
	wait(func() bool { return !panel.InfoLoading() && !panel.CountLoading() })
	if panel.Count() == nil || *panel.Count() != 3 || panel.Info() == nil || panel.Info().Engine != "Firebird" {
		t.Fatal("native inspector", panel.InfoError(), panel.CountError())
	}
	locale := "zh-Hans"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	tester := ui.NewTester(func(c *ui.Context) {
		theme.Apply(c)
		s.Consume(c.Services())
		ui.Row(c).Fill().Children(func() {
			ui.Box(c).Grow(1).MinWidth(0).FillHeight().Children(func() { s.View(c, d) })
			ui.Box(c).Width(320).FillHeight().Children(func() { s.InspectorView(c, d) })
		})
		s.Modals(c)
	}, 1280, 800)
	capture := func(name string) {
		t.Helper()
		tester.Frame()
		f, e := os.Create(filepath.Join(fixture.Directory, name+".png"))
		if e != nil {
			t.Fatal(e)
		}
		e = png.Encode(f, tester.Image())
		f.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
	for _, lang := range []string{"zh-Hans", "en"} {
		locale = lang
		capture(lang + "-firebird-grid")
		if !tester.HasText("amount") {
			t.Fatal("shared grid header missing", tester.Texts())
		}
	}
	s.changeMySQLDataPage(ui.Services{}, d, 2)
	wait(func() bool { return !d.loading })
	if d.err != "" || len(d.page.Rows) != 1 || d.page.Rows[0][0].Text != "9223372036854775807" || !d.page.Rows[0][3].Truncated {
		t.Fatal("shared next page", d.err)
	}
	capture("en-firebird-bounded-values")
	d.selectedRow, d.grid.Cells.Cursor = 0, "note"
	panel = s.inspectorPanel(d)
	s.inspector.ShowField(panel)
	s.inspector.LoadChunk(panel, nil)
	wait(func() bool { return !panel.ChunkLoading() })
	if panel.ChunkError() != "" || panel.ChunkNext() > 1024 || panel.ChunkNext() == 0 || panel.ChunkTotal() != 163840 {
		t.Fatal("original shared field chunk", panel.ChunkError(), panel.ChunkTotal())
	}
	capture("en-firebird-field-chunk")
	s.inspector.LoadChunk(panel, nil)
	var chunk chunkResult
	select {
	case chunk = <-panel.chunkResults:
	case <-time.After(30 * time.Second):
		t.Fatal("original field read missing")
	}
	if chunk.err != nil {
		t.Fatal(chunk.err)
	}
	chunks := make(chan chunkResult, 1)
	chunks <- chunk
	panel.chunkResults = chunks
	d.grid.Cells.Cursor = "binary"
	s.Consume(ui.Services{})
	if panel.ChunkText() != "" || panel.ChunkLoading() {
		t.Fatal("old field published to new selection")
	}
	s.inspector.LoadChunk(panel, nil)
	wait(func() bool { return !panel.ChunkLoading() })
	if panel.ChunkError() != "" || panel.ChunkNext() != 1024 || panel.ChunkTotal() != 1048576 || !strings.HasPrefix(panel.ChunkText(), "0x00010203") {
		t.Fatal("binary shared field chunk", panel.ChunkError())
	}
	panel.info.fieldMode = false

	cached := d.page
	s.Load(ui.Services{}, d, true)
	var parked mysqlDataResult
	select {
	case parked = <-d.results:
	case <-time.After(30 * time.Second):
		t.Fatal("original read missing")
	}
	if parked.err != nil {
		t.Fatal(parked.err)
	}
	buffer := make(chan mysqlDataResult, 1)
	buffer <- parked
	d.results = buffer
	active.ProfileID = 10199
	s.Consume(ui.Services{})
	if !d.loading || d.page != cached || len(buffer) != 1 {
		t.Fatal("parked read published to foreign profile")
	}
	active.ProfileID = 10102
	s.Consume(ui.Services{})
	if d.loading || d.err != "" || d.page == cached {
		t.Fatal("original parked read not delivered", d.err)
	}
	cached = d.page
	s.Load(ui.Services{}, d, true)
	select {
	case parked = <-d.results:
	case <-time.After(30 * time.Second):
		t.Fatal("stale read missing")
	}
	if parked.err != nil {
		t.Fatal(parked.err)
	}
	if e = current.Close(); e != nil {
		t.Fatal(e)
	}
	current, e = provider.OpenManaged(context.Background(), 10102, cfg, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	active.Generation++
	buffer = make(chan mysqlDataResult, 1)
	buffer <- parked
	d.results = buffer
	s.Consume(ui.Services{})
	if d.loading || d.page != cached || d.err == "" {
		t.Fatal("retired generation replaced original page")
	}
	s.Close(d)
	d = s.OpenObject(2, object, current.Capabilities())
	d.limit = 2
	s.Load(ui.Services{}, d, false)
	wait(func() bool { return !d.loading })
	if d.err != "" || len(d.page.Rows) != 2 {
		t.Fatal("explicit fresh document", d.err)
	}
	s.Load(ui.Services{}, d, true)
	s.Close(d)
	if !d.closed || d.page != nil || d.results != nil {
		t.Fatal("closed document retained live data")
	}
	report, _ := json.MarshalIndent(map[string]any{"shared_grid": true, "editable_table_permissions": true, "bilingual_headless_images": true, "native_desktop": false, "parked_original_read": true, "retired_generation_rejected": true, "explicit_new_document": true, "closed_document_released": true, "field_chunks_bound_to_original_selection": true}, "", "  ")
	if e = os.WriteFile(filepath.Join(fixture.Directory, "grid101.json"), report, 0600); e != nil {
		t.Fatal(e)
	}
}
