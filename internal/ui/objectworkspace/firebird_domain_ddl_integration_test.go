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

func TestFirebirdNativeObjectDomainCreationSnapshots(t *testing.T) {
	f, c, provider := firebirdObjectSetup(t)
	ctx := context.Background()
	current, err := provider.OpenManaged(ctx, 11520, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	q, err := current.ReserveQuery(11520)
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
	execute(`CREATE DOMAIN " Ui.Domain115" AS VARCHAR(12) CHARACTER SET UTF8 DEFAULT '猫' NOT NULL CHECK(CHAR_LENGTH(VALUE)>0) COLLATE UNICODE_CI_AI`)
	execute(`COMMENT ON DOMAIN " Ui.Domain115" IS 'original ''猫'' comment  '`)
	execute(`CREATE TABLE " Ui.Table115"("ID" INTEGER PRIMARY KEY,"Value" " Ui.Domain115" DEFAULT 'override',"Again" " Ui.Domain115")`)
	active := Session{ProfileID: 11520, Generation: 1, Connected: true}
	s := New(Dependencies{Session: func() Session { return active }, MetadataFor: func(id int64) (contract.MetadataProvider, error) {
		if id != 11520 {
			return nil, contract.ErrUnsupported
		}
		return current, nil
	}})
	defer s.CloseAll()
	d := s.OpenQualifiedStructure(11520, current.Namespace("").Object("table", " Ui.Table115"), "表")
	wait := func(done func() bool) {
		t.Helper()
		until := time.Now().Add(30 * time.Second)
		for !done() && time.Now().Before(until) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if !done() {
			t.Fatal("domain creation snapshot did not settle")
		}
	}
	ddl := func() string {
		if d.data != nil {
			for _, def := range d.data.Definitions {
				if def.Kind == "DOMAIN DDL" && def.Name == " Ui.Domain115" {
					return def.SQL
				}
			}
		}
		return ""
	}
	s.Load(d, nil, false)
	wait(func() bool { return !d.loading })
	if d.err != "" || ddl() == "" {
		t.Fatal("native domain creation unavailable", d.err)
	}
	original := ddl()
	for _, fragment := range []string{`CREATE DOMAIN " Ui.Domain115" AS VARCHAR(12) CHARACTER SET "UTF8"`, `DEFAULT '猫'`, `NOT NULL`, `CHECK(CHAR_LENGTH(VALUE)>0)`, `COLLATE "UNICODE_CI_AI"`} {
		if !strings.Contains(original, fragment) {
			t.Fatal("native domain clause missing", fragment)
		}
	}
	count := 0
	for _, def := range d.data.Definitions {
		if def.Kind == "DOMAIN DDL" {
			count++
		}
	}
	if count != 1 {
		t.Fatal("repeated domain dependency", count)
	}

	d.page = 4
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, d) }, 1280, 800)
	for _, lang := range []string{"en", "zh-Hans"} {
		locale = lang
		tt.Frame()
		if !tt.HasText(original) || !tt.HasText("DOMAIN DDL ·  Ui.Domain115") || !tt.HasText(`COMMENT ON DOMAIN " Ui.Domain115" IS 'original ''猫'' comment  '`) {
			t.Fatal("complete domain creation presentation", lang)
		}
		file, e := os.Create(filepath.Join(f.Directory, lang+"-firebird-domain-ddl115.png"))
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
	active.ProfileID = 11521
	until := time.Now().Add(30 * time.Second)
	for len(d.results) == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	s.Consume(ui.Services{})
	if len(d.results) == 0 || !d.loading || d.data != cached {
		t.Fatal("foreign profile consumed domain creation")
	}
	active.ProfileID = 11520
	wait(func() bool { return !d.loading })
	execute(`ALTER DOMAIN " Ui.Domain115" SET DEFAULT 'fresh'`)
	if ddl() != original {
		t.Fatal("cached original table changed without refresh")
	}
	cached = d.data
	s.Load(d, nil, true)
	active.Generation++
	wait(func() bool { return !d.loading })
	if d.data != cached || d.err == "" {
		t.Fatal("retired generation replaced domain creation")
	}
	s.Load(d, nil, true)
	wait(func() bool { return !d.loading })
	if d.err != "" || !strings.Contains(ddl(), "DEFAULT 'fresh'") {
		t.Fatal("explicit refreshed domain definition", d.err)
	}
	cached = d.data
	s.Load(d, nil, true)
	s.Cancel(d)
	if d.loading || d.data != cached {
		t.Fatal("cancel lost original domain creation")
	}
	s.Load(d, nil, true)
	wait(func() bool { return !d.loading })
	if d.err != "" || !strings.Contains(ddl(), "DEFAULT 'fresh'") {
		t.Fatal("domain source cancel recovery", d.err)
	}
	s.Load(d, nil, true)
	s.Close(d)
	s.Consume(ui.Services{})
	if d.data != nil || d.results != nil || d.loading {
		t.Fatal("closed domain source retained work")
	}
	raw, _ := json.Marshal(map[string]any{"native_desktop": false, "bilingual_complete_domain_creation": true, "exact_domain_type_default_check_comment": true, "parked_original_profile": true, "stale_generation_preserves_cache": true, "explicit_refresh": true, "cancel_retains_cache": true, "close_releases": true})
	if err = os.WriteFile(filepath.Join(f.Directory, "object-domain-ddl115.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
