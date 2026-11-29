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

func TestFirebirdNativeObjectDialectOneMetadataSnapshots(t *testing.T) {
	f, c, provider := firebirdObjectSetup(t)
	ctx := context.Background()
	admin, err := provider.OpenManaged(ctx, 11720, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	seed, err := admin.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer seed.Release()
	execute := func(sql string) {
		t.Helper()
		if _, err := seed.Execute(ctx, c.Database, sql); err != nil {
			t.Fatal(err)
		}
	}
	execute(`CREATE TABLE " Ui.Dialect117"("id" BIGINT PRIMARY KEY,"amount" NUMERIC(38,8) DEFAULT 1.125,"text" VARCHAR(20) CHARACTER SET UTF8)`)
	execute(`COMMENT ON TABLE " Ui.Dialect117" IS 'dialect one metadata 猫'`)
	c.SQLDialect = 1
	current, err := provider.OpenManaged(ctx, 11721, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	q, err := current.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	queryIdentity := func() string {
		t.Helper()
		r, err := q.Execute(ctx, c.Database, `SELECT CURRENT_CONNECTION,"literal" FROM RDB$DATABASE`)
		if err != nil || len(r.Sets) != 1 || len(r.Sets[0].Rows) != 1 || r.Sets[0].Rows[0][1].Text != "literal" {
			t.Fatal("SQL dialect changed by metadata UI", err)
		}
		return r.Sets[0].Rows[0][0].Text
	}
	originalAttachment := queryIdentity()
	active := Session{ProfileID: 11721, Generation: 1, Connected: true}
	s := New(Dependencies{Session: func() Session { return active }, MetadataFor: func(id int64) (contract.MetadataProvider, error) {
		if id != 11721 {
			return nil, contract.ErrUnsupported
		}
		return current, nil
	}})
	defer s.CloseAll()
	d := s.OpenQualifiedStructure(11721, current.Namespace("").Object("table", " Ui.Dialect117"), "表")
	wait := func(done func() bool) {
		t.Helper()
		until := time.Now().Add(30 * time.Second)
		for !done() && time.Now().Before(until) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if !done() {
			t.Fatal("dialect metadata did not settle")
		}
	}
	ddl := func() string {
		if d.data != nil {
			for _, v := range d.data.Definitions {
				if v.Kind == "TABLE DDL" {
					return v.SQL
				}
			}
		}
		return ""
	}
	s.Load(d, nil, false)
	wait(func() bool { return !d.loading })
	if d.err != "" || d.data == nil || len(d.data.Columns) != 3 || !strings.Contains(ddl(), `"amount" NUMERIC(38,8) DEFAULT 1.125`) {
		t.Fatal("dialect one native structure unavailable", d.err)
	}
	if queryIdentity() != originalAttachment {
		t.Fatal("structure loading replaced query connection")
	}
	d.page = 4
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, d) }, 1280, 800)
	for _, lang := range []string{"en", "zh-Hans"} {
		locale = lang
		tt.Frame()
		if !tt.HasText(ddl()) || !tt.HasText("TABLE DDL ·  Ui.Dialect117") {
			t.Fatal("dialect metadata presentation", lang)
		}
		file, err := os.Create(filepath.Join(f.Directory, lang+"-firebird-dialect117.png"))
		if err != nil {
			t.Fatal(err)
		}
		err = png.Encode(file, tt.Image())
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	cached := d.data
	s.Load(d, nil, true)
	active.ProfileID = 11722
	until := time.Now().Add(30 * time.Second)
	for len(d.results) == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	s.Consume(ui.Services{})
	if len(d.results) == 0 || !d.loading || d.data != cached {
		t.Fatal("foreign profile consumed original dialect metadata")
	}
	active.ProfileID = 11721
	wait(func() bool { return !d.loading })
	execute(`ALTER TABLE " Ui.Dialect117" ADD "later" INTEGER`)
	cached = d.data
	s.Load(d, nil, true)
	active.Generation++
	wait(func() bool { return !d.loading })
	if d.data != cached || d.err == "" {
		t.Fatal("stale generation changed dialect metadata")
	}
	s.Load(d, nil, true)
	wait(func() bool { return !d.loading })
	if d.err != "" || len(d.data.Columns) != 4 {
		t.Fatal("explicit dialect metadata refresh", d.err)
	}
	cached = d.data
	s.Load(d, nil, true)
	s.Cancel(d)
	if d.loading || d.data != cached {
		t.Fatal("cancel lost original dialect metadata")
	}
	s.Load(d, nil, true)
	wait(func() bool { return !d.loading })
	if d.err != "" {
		t.Fatal(d.err)
	}
	if queryIdentity() != originalAttachment {
		t.Fatal("metadata lifecycle replaced original SQL attachment")
	}
	s.Load(d, nil, true)
	s.Close(d)
	s.Consume(ui.Services{})
	if d.data != nil || d.results != nil || d.loading {
		t.Fatal("closed dialect metadata retains requests")
	}
	raw, _ := json.Marshal(map[string]any{"native_desktop": false, "bilingual_native_dialect_one_metadata": true, "exact_bigint_decimal_types": true, "original_sql_dialect_attachment_preserved": true, "parked_original_profile": true, "stale_generation_preserves_cache": true, "explicit_refresh": true, "cancel_retains_cache": true, "close_releases": true})
	if err := os.WriteFile(filepath.Join(f.Directory, "object-dialect117.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
