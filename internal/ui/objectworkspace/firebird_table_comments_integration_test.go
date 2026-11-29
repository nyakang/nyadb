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

func TestFirebirdNativeObjectTableCommentSnapshots(t *testing.T) {
	f, c, provider := firebirdObjectSetup(t)
	ctx := context.Background()
	current, err := provider.OpenManaged(ctx, 11420, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	q, err := current.ReserveQuery(11420)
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
	execute(`CREATE TABLE " Ui.Table114"("ID" INTEGER PRIMARY KEY,"Gone" INTEGER,"Value" INTEGER DEFAULT 3)`)
	execute(`ALTER TABLE " Ui.Table114" DROP "Gone"`)
	execute(`COMMENT ON TABLE " Ui.Table114" IS 'table original 猫  '`)
	execute(`COMMENT ON COLUMN " Ui.Table114"."Value" IS 'field original ''猫''  '`)
	active := Session{ProfileID: 11420, Generation: 1, Connected: true}
	s := New(Dependencies{Session: func() Session { return active }, MetadataFor: func(id int64) (contract.MetadataProvider, error) {
		if id != 11420 {
			return nil, contract.ErrUnsupported
		}
		return current, nil
	}})
	defer s.CloseAll()
	d := s.OpenQualifiedStructure(11420, current.Namespace("").Object("table", " Ui.Table114"), "表")
	wait := func(done func() bool) {
		t.Helper()
		until := time.Now().Add(30 * time.Second)
		for !done() && time.Now().Before(until) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if !done() {
			t.Fatal("table comment snapshot did not settle")
		}
	}
	ddl := func() string {
		if d.data != nil {
			for _, def := range d.data.Definitions {
				if def.Kind == "COLUMN COMMENT DDL" && def.Name == "Value" {
					return def.SQL
				}
			}
		}
		return ""
	}
	s.Load(d, nil, false)
	wait(func() bool { return !d.loading })
	if d.err != "" || ddl() == "" {
		t.Fatal("native table comment unavailable", d.err)
	}
	original := ddl()
	if original != `COMMENT ON COLUMN " Ui.Table114"."Value" IS 'field original ''猫''  '` || len(d.data.Columns) != 2 || d.data.Columns[1].Position != 3 || d.data.Columns[1].Comment != "field original '猫'  " {
		t.Fatal("complete sparse column/comment metadata missing")
	}

	d.page = 4
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, d) }, 1280, 800)
	for _, lang := range []string{"en", "zh-Hans"} {
		locale = lang
		tt.Frame()
		if !tt.HasText(original) || !tt.HasText("COLUMN COMMENT DDL · Value") || !tt.HasText(`COMMENT ON TABLE " Ui.Table114" IS 'table original 猫  '`) {
			t.Fatal("complete table comment presentation", lang)
		}
		file, e := os.Create(filepath.Join(f.Directory, lang+"-firebird-table-comments114.png"))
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
	active.ProfileID = 11421
	until := time.Now().Add(30 * time.Second)
	for len(d.results) == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	s.Consume(ui.Services{})
	if len(d.results) == 0 || !d.loading || d.data != cached {
		t.Fatal("foreign profile consumed table comment")
	}
	active.ProfileID = 11420
	wait(func() bool { return !d.loading })
	execute(`COMMENT ON COLUMN " Ui.Table114"."Value" IS 'fresh comment  '`)
	if ddl() != original {
		t.Fatal("cached original table changed without refresh")
	}
	cached = d.data
	s.Load(d, nil, true)
	active.Generation++
	wait(func() bool { return !d.loading })
	if d.data != cached || d.err == "" {
		t.Fatal("retired generation replaced table comment")
	}
	s.Load(d, nil, true)
	wait(func() bool { return !d.loading })
	if d.err != "" || !strings.HasSuffix(ddl(), "IS 'fresh comment  '") {
		t.Fatal("explicit refreshed comment definition", d.err)
	}
	cached = d.data
	s.Load(d, nil, true)
	s.Cancel(d)
	if d.loading || d.data != cached {
		t.Fatal("cancel lost original table comment")
	}
	s.Load(d, nil, true)
	wait(func() bool { return !d.loading })
	if d.err != "" || !strings.HasSuffix(ddl(), "IS 'fresh comment  '") {
		t.Fatal("comment source cancel recovery", d.err)
	}
	s.Load(d, nil, true)
	s.Close(d)
	s.Consume(ui.Services{})
	if d.data != nil || d.results != nil || d.loading {
		t.Fatal("closed comment source retained work")
	}
	raw, _ := json.Marshal(map[string]any{"native_desktop": false, "bilingual_complete_comments_and_sparse_columns": true, "complete_native_comment_whitespace": true, "parked_original_profile": true, "stale_generation_preserves_cache": true, "explicit_refresh": true, "cancel_retains_cache": true, "close_releases": true})
	if err = os.WriteFile(filepath.Join(f.Directory, "object-table-comments114.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
