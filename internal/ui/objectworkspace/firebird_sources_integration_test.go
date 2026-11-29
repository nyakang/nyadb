package objectworkspace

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
	"github.com/nyakang/nyadb/internal/services/driverstore"
	"github.com/nyakang/nyadb/internal/services/firebird"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

type firebirdObjectFixture struct {
	Archive, SHA256, Version, Directory, Host, Database string
	Port                                                int
}

func firebirdObjectSetup(t *testing.T) (firebirdObjectFixture, connections.FirebirdManagedConfig, firebird.Provider) {
	t.Helper()
	if os.Getenv("NYADB_FIREBIRD_IT") != "1" {
		t.Skip("requires owned real Firebird fixture")
	}
	var fixture firebirdObjectFixture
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
	// Race instrumentation includes complete package/JRE validation before launch.
	if os.Getenv("NYADB_FIREBIRD_RACE") == "1" {
		cfg.ConnectTimeoutSeconds = 120
	}
	provider := firebird.Provider{Store: store, Started: started}
	return fixture, cfg, provider
}

func TestFirebirdNativeObjectConstraintSourcesLifecycle(t *testing.T) {
	f, c, provider := firebirdObjectSetup(t)
	ctx := context.Background()
	current, e := provider.OpenManaged(ctx, 10620, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer current.Close()
	q, e := current.ReserveQuery(10620)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Release()
	execute := func(sql string) {
		t.Helper()
		if _, e = q.Execute(ctx, c.Database, sql); e != nil {
			t.Fatal(e)
		}
	}
	execute(`CREATE DOMAIN "UiDomain106" AS INTEGER DEFAULT 7 CHECK (VALUE>=0)`)
	execute(`CREATE TABLE "UiCatalog106" ("id" BIGINT GENERATED ALWAYS AS IDENTITY (START WITH -123 INCREMENT BY -7) PRIMARY KEY,"value" "UiDomain106","explicit" INTEGER DEFAULT NULL,"computed" COMPUTED BY ("value"+2),CONSTRAINT "Check UI 猫106" CHECK ("value"<100))`)
	active := Session{ProfileID: 10620, Generation: 1, Connected: true}
	s := New(Dependencies{Session: func() Session { return active }, MetadataFor: func(id int64) (contract.MetadataProvider, error) {
		if id != 10620 {
			return nil, contract.ErrUnsupported
		}
		return current, nil
	}})
	defer s.CloseAll()
	d := s.OpenQualifiedStructure(10620, current.Namespace("").Object("table", "UiCatalog106"), "表")
	wait := func(done func() bool) {
		t.Helper()
		until := time.Now().Add(30 * time.Second)
		for !done() && time.Now().Before(until) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if !done() {
			t.Fatal("original structure did not settle")
		}
	}
	s.Load(d, nil, false)
	wait(func() bool { return !d.loading })
	if d.err != "" || d.data == nil {
		t.Fatal("native source load", d.err)
	}
	d.page = 4
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	tester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, d) }, 1280, 800)
	for _, lang := range []string{"en", "zh-Hans"} {
		locale = lang
		tester.Frame()
		if lang == "en" && !tester.HasText("Definitions") {
			t.Fatal("definitions tab is not localized")
		}
		if !tester.HasText(`CHECK ("value"<100)`) || !tester.HasText("GENERATED ALWAYS AS IDENTITY (START WITH -123 INCREMENT BY -7)") || !tester.HasText("DEFAULT NULL") {
			t.Fatal("native complete sources missing from UI", lang)
		}
		file, e := os.Create(filepath.Join(f.Directory, lang+"-firebird-catalog106.png"))
		if e != nil {
			t.Fatal(e)
		}
		e = png.Encode(file, tester.Image())
		file.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
	original := d.data
	// Real reads may finish while another profile is active; only the original
	// document may consume that privately buffered result.
	s.Load(d, nil, true)
	active.ProfileID = 10621
	until := time.Now().Add(30 * time.Second)
	for len(d.results) == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if len(d.results) == 0 {
		t.Fatal("parked source result absent")
	}
	s.Consume(ui.Services{})
	if !d.loading || d.data != original {
		t.Fatal("foreign profile consumed source")
	}
	active.ProfileID = 10620
	wait(func() bool { return !d.loading })
	if d.err != "" || d.data == original {
		t.Fatal("original source completion missing", d.err)
	}
	// A late result from the previous generation may settle loading but cannot
	// replace the already displayed native definition.
	original = d.data
	s.Load(d, nil, true)
	active.Generation++
	wait(func() bool { return !d.loading })
	if d.data != original || d.err == "" {
		t.Fatal("retired source replaced cached definition")
	}
	locale = "en"
	tester.Frame()
	if !tester.HasText("The original database session has expired. Refresh table structure explicitly.") {
		t.Fatal("retired native metadata explanation not localized")
	}
	file, captureErr := os.Create(filepath.Join(f.Directory, "en-firebird-catalog106-retired.png"))
	if captureErr != nil {
		t.Fatal(captureErr)
	}
	captureErr = png.Encode(file, tester.Image())
	file.Close()
	if captureErr != nil {
		t.Fatal(captureErr)
	}
	s.Load(d, nil, true)
	wait(func() bool { return !d.loading })
	if d.err != "" || d.data == nil {
		t.Fatal("explicit metadata refresh", d.err)
	}
	// Cancellation revokes only this read and retains the complete prior source.
	original = d.data
	s.Load(d, nil, true)
	s.Cancel(d)
	if d.loading || d.data != original {
		t.Fatal("cancel discarded original source")
	}
	s.Load(d, nil, true)
	wait(func() bool { return !d.loading })
	if d.err != "" {
		t.Fatal("cancel recovery", d.err)
	}
	s.Load(d, nil, true)
	s.Close(d)
	s.Consume(ui.Services{})
	if d.data != nil || d.results != nil || d.loading {
		t.Fatal("closed source document retained work")
	}
	raw, _ := json.Marshal(map[string]any{"native_desktop": false, "native_sources_displayed": true, "parked_original_profile": true, "retired_generation_preserves_cache": true, "explicit_refresh_and_cancel": true, "close_releases_metadata": true})
	if e = os.WriteFile(filepath.Join(f.Directory, "object-catalog106.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
