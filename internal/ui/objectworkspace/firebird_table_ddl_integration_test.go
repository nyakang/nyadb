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

func TestFirebirdNativeObjectTableCreationSnapshots(t *testing.T) {
	f, c, provider := firebirdObjectSetup(t)
	ctx := context.Background()
	current, err := provider.OpenManaged(ctx, 11220, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	q, err := current.ReserveQuery(11220)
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
	execute(`CREATE DOMAIN " UiDomain112" AS VARCHAR(8) CHARACTER SET UTF8 DEFAULT '猫' NOT NULL CHECK(CHAR_LENGTH(VALUE)>0)`)
	execute(`CREATE TABLE " Ui.Table112"("ID" BIGINT GENERATED ALWAYS AS IDENTITY(START WITH -7 INCREMENT BY -2)," Value" " UiDomain112" DEFAULT 'text',"Number" INTEGER DEFAULT 3 CONSTRAINT " NN112" NOT NULL,"Computed" COMPUTED BY ("Number"+1),CONSTRAINT " PK112" PRIMARY KEY("ID") USING DESCENDING INDEX " PKIndex112",CONSTRAINT " Check112" CHECK("Number">0)) SQL SECURITY INVOKER`)
	active := Session{ProfileID: 11220, Generation: 1, Connected: true}
	s := New(Dependencies{Session: func() Session { return active }, MetadataFor: func(id int64) (contract.MetadataProvider, error) {
		if id != 11220 {
			return nil, contract.ErrUnsupported
		}
		return current, nil
	}})
	defer s.CloseAll()
	d := s.OpenQualifiedStructure(11220, current.Namespace("").Object("table", " Ui.Table112"), "表")
	wait := func(done func() bool) {
		t.Helper()
		until := time.Now().Add(30 * time.Second)
		for !done() && time.Now().Before(until) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if !done() {
			t.Fatal("table creation snapshot did not settle")
		}
	}
	ddl := func() string {
		if d.data != nil {
			for _, def := range d.data.Definitions {
				if def.Kind == "TABLE DDL" {
					return def.SQL
				}
			}
		}
		return ""
	}
	s.Load(d, nil, false)
	wait(func() bool { return !d.loading })
	if d.err != "" || ddl() == "" {
		t.Fatal("native table creation unavailable", d.err)
	}
	original := ddl()
	for _, fragment := range []string{`CREATE TABLE " Ui.Table112"`, `" Value" " UiDomain112" DEFAULT 'text'`, `GENERATED ALWAYS AS IDENTITY (START WITH -7 INCREMENT BY -2)`, `CONSTRAINT " NN112" NOT NULL`, `USING DESCENDING INDEX " PKIndex112"`, `SQL SECURITY INVOKER`} {
		if !strings.Contains(original, fragment) {
			t.Fatal("complete original table clause missing", fragment)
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
		if !tt.HasText(original) || !tt.HasText("TABLE DDL ·  Ui.Table112") {
			t.Fatal("complete table creation presentation", lang)
		}
		file, e := os.Create(filepath.Join(f.Directory, lang+"-firebird-table-ddl112.png"))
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
	active.ProfileID = 11221
	until := time.Now().Add(30 * time.Second)
	for len(d.results) == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	s.Consume(ui.Services{})
	if len(d.results) == 0 || !d.loading || d.data != cached {
		t.Fatal("foreign profile consumed table creation")
	}
	active.ProfileID = 11220
	wait(func() bool { return !d.loading })
	execute(`ALTER TABLE " Ui.Table112" ALTER "Number" SET DEFAULT 9`)
	if ddl() != original {
		t.Fatal("cached original table changed without refresh")
	}
	cached = d.data
	s.Load(d, nil, true)
	active.Generation++
	wait(func() bool { return !d.loading })
	if d.data != cached || d.err == "" {
		t.Fatal("retired generation replaced table creation")
	}
	s.Load(d, nil, true)
	wait(func() bool { return !d.loading })
	if d.err != "" || !strings.Contains(ddl(), "DEFAULT 9") {
		t.Fatal("explicit refreshed table definition", d.err)
	}
	cached = d.data
	s.Load(d, nil, true)
	s.Cancel(d)
	if d.loading || d.data != cached {
		t.Fatal("cancel lost original table creation")
	}
	s.Load(d, nil, true)
	wait(func() bool { return !d.loading })
	if d.err != "" || !strings.Contains(ddl(), "DEFAULT 9") {
		t.Fatal("table source cancel recovery", d.err)
	}
	s.Load(d, nil, true)
	s.Close(d)
	s.Consume(ui.Services{})
	if d.data != nil || d.results != nil || d.loading {
		t.Fatal("closed table source retained work")
	}
	raw, _ := json.Marshal(map[string]any{"native_desktop": false, "bilingual_complete_table_creation": true, "exact_constraints_identity_domain": true, "parked_original_profile": true, "stale_generation_preserves_cache": true, "explicit_refresh": true, "cancel_retains_cache": true, "close_releases": true})
	if err = os.WriteFile(filepath.Join(f.Directory, "object-table-ddl112.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
