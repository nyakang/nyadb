package objectworkspace

import (
	"context"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

func TestFirebirdNativeObjectLegacyNumericMetadata(t *testing.T) {
	f, c, provider := firebirdObjectSetup(t)
	c.Database = os.Getenv("NYADB_FIREBIRD_DIALECT1_DATABASE")
	if c.Database == "" {
		t.Fatal("owned dialect1 database missing")
	}
	c.SQLDialect = 1
	ctx := context.Background()
	current, err := provider.OpenManaged(ctx, 11820, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	q, err := current.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	for _, sql := range []string{`CREATE TABLE LEGACY_UI118(N NUMERIC(15,2),STAMP DATE,CHECK(N>=0))`, `COMMENT ON TABLE LEGACY_UI118 IS 'original legacy 猫'`} {
		if _, err = q.Execute(ctx, c.Database, sql); err != nil {
			t.Fatal(err)
		}
	}
	s := New(Dependencies{Session: func() Session { return Session{ProfileID: 11820, Generation: 1, Connected: true} }, MetadataFor: func(id int64) (contract.MetadataProvider, error) {
		if id != 11820 {
			return nil, contract.ErrUnsupported
		}
		return current, nil
	}})
	defer s.CloseAll()
	d := s.OpenQualifiedStructure(11820, current.Namespace("").Object("table", "LEGACY_UI118"), "表")
	s.Load(d, nil, false)
	until := time.Now().Add(30 * time.Second)
	for d.loading && time.Now().Before(until) {
		s.Consume(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	if d.loading || d.err != "" || d.data == nil || len(d.data.Columns) != 2 {
		t.Fatal("original legacy metadata unavailable", d.err)
	}
	for _, definition := range d.data.Definitions {
		if definition.Kind == "TABLE DDL" {
			t.Fatal("lossy native declaration visible")
		}
	}
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, d) }, 1280, 800)
	for _, lang := range []string{"en", "zh-Hans"} {
		locale = lang
		for _, page := range []int{0, 4} {
			d.page = page
			tt.Frame()
			tt.Frame()
			file, e := os.Create(filepath.Join(f.Directory, lang+"-firebird-legacy118-"+strconv.Itoa(page)+".png"))
			if e != nil {
				t.Fatal(e)
			}
			e = png.Encode(file, tt.Image())
			file.Close()
			if e != nil {
				t.Fatal(e)
			}
			if page == 0 && (!tt.HasText("NUMERIC") || !tt.HasText("18") || !tt.HasText("2") || !tt.HasText("TIMESTAMP")) || page == 4 && (!tt.HasText("CHECK(N>=0)") || !tt.HasText("COMMENT ON TABLE \"LEGACY_UI118\" IS 'original legacy 猫'")) {
				t.Fatalf("original legacy fields/source missing %s %d: %#v", lang, page, d.data.Columns)
			}
		}
	}
	raw, _ := json.Marshal(map[string]any{"native_desktop": false, "native_database_dialect": 1, "bilingual_original_fields_check_comment": true, "lossy_table_ddl_absent": true})
	if err = os.WriteFile(filepath.Join(f.Directory, "object-legacy118.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
