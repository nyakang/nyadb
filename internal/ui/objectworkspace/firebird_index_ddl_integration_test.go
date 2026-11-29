package objectworkspace

import (
	"context"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

func TestFirebirdNativeObjectIndexCreationSnapshots(t *testing.T) {
	f, c, provider := firebirdObjectSetup(t)
	ctx := context.Background()
	current, err := provider.OpenManaged(ctx, 11320, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	q, err := current.ReserveQuery(11320)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	execute := func(sql string) {
		t.Helper()
		if _, e := q.Execute(ctx, c.Database, sql); e != nil {
			t.Fatal(sql, e)
		}
	}
	execute(`CREATE TABLE " Ui.Table113"("ID" INTEGER PRIMARY KEY,"Value" INTEGER,"Text" VARCHAR(20) CHARACTER SET UTF8)`)
	execute(`CREATE UNIQUE DESCENDING INDEX " Ui.Index113" ON " Ui.Table113"("Text","Value") WHERE "Value">0`)
	execute(`ALTER INDEX " Ui.Index113" INACTIVE`)
	execute(`CREATE INDEX "Ui.Expression113" ON " Ui.Table113" COMPUTED BY (UPPER("Text"))`)
	execute(`COMMENT ON INDEX " Ui.Index113" IS 'original ''猫'' comment'`)
	active := Session{ProfileID: 11320, Generation: 1, Connected: true}
	s := New(Dependencies{Session: func() Session { return active }, MetadataFor: func(id int64) (contract.MetadataProvider, error) {
		if id != 11320 {
			return nil, contract.ErrUnsupported
		}
		return current, nil
	}})
	defer s.CloseAll()
	d := s.OpenQualifiedStructure(11320, current.Namespace("").Object("table", " Ui.Table113"), "表")
	wait := func(done func() bool) {
		t.Helper()
		until := time.Now().Add(30 * time.Second)
		for !done() && time.Now().Before(until) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if !done() {
			t.Fatal("index creation snapshot did not settle")
		}
	}
	ddl := func() string {
		if d.data != nil {
			for _, def := range d.data.Definitions {
				if def.Kind == "INDEX DDL" && def.Name == " Ui.Index113" {
					return def.SQL
				}
			}
		}
		return ""
	}
	s.Load(d, nil, false)
	wait(func() bool { return !d.loading })
	if d.err != "" || ddl() == "" {
		t.Fatal("native index creation unavailable", d.err)
	}
	original := ddl()
	for _, fragment := range []string{`CREATE UNIQUE DESCENDING INDEX " Ui.Index113" ON " Ui.Table113" ("Text", "Value")`, `WHERE "Value">0`, `ALTER INDEX " Ui.Index113" INACTIVE`} {
		if !strings.Contains(original, fragment) {
			t.Fatal("complete original index clause missing", fragment)
		}
	}

	d.page = 4
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, d) }, 1280, 800)
	for _, lang := range []string{"en", "zh-Hans"} {
		locale = lang
		tt.Frame()
		if !tt.HasText(original) || !tt.HasText("INDEX DDL ·  Ui.Index113") || !tt.HasText(`COMMENT ON INDEX " Ui.Index113" IS 'original ''猫'' comment'`) {
			t.Fatal("complete index creation presentation", lang)
		}
		file, e := os.Create(filepath.Join(f.Directory, lang+"-firebird-index-ddl113.png"))
		if e != nil {
			t.Fatal(e)
		}
		e = png.Encode(file, tt.Image())
		file.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
	cached := d.data
	s.Load(d, nil, true)
	active.ProfileID = 11321
	until := time.Now().Add(30 * time.Second)
	for len(d.results) == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	s.Consume(ui.Services{})
	if len(d.results) == 0 || !d.loading || d.data != cached {
		t.Fatal("foreign profile consumed index creation")
	}
	active.ProfileID = 11320
	wait(func() bool { return !d.loading })
	execute(`ALTER INDEX " Ui.Index113" ACTIVE`)
	if ddl() != original {
		t.Fatal("cached original table changed without refresh")
	}
	cached = d.data
	s.Load(d, nil, true)
	active.Generation++
	wait(func() bool { return !d.loading })
	if d.data != cached || d.err == "" {
		t.Fatal("retired generation replaced index creation")
	}
	s.Load(d, nil, true)
	wait(func() bool { return !d.loading })
	if d.err != "" || ddl() == "" || strings.Contains(ddl(), "INACTIVE") {
		t.Fatal("explicit refreshed index definition", d.err)
	}
	cached = d.data
	s.Load(d, nil, true)
	s.Cancel(d)
	if d.loading || d.data != cached {
		t.Fatal("cancel lost original index creation")
	}
	s.Load(d, nil, true)
	wait(func() bool { return !d.loading })
	if d.err != "" || ddl() == "" || strings.Contains(ddl(), "INACTIVE") {
		t.Fatal("index source cancel recovery", d.err)
	}
	s.Load(d, nil, true)
	s.Close(d)
	s.Consume(ui.Services{})
	if d.data != nil || d.results != nil || d.loading {
		t.Fatal("closed index source retained work")
	}
	raw, _ := json.Marshal(map[string]any{"native_desktop": false, "bilingual_complete_index_creation": true, "exact_index_order_expression_predicate_comments": true, "parked_original_profile": true, "stale_generation_preserves_cache": true, "explicit_refresh": true, "cancel_retains_cache": true, "close_releases": true})
	if err = os.WriteFile(filepath.Join(f.Directory, "object-index-ddl113.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
