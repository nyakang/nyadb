package objectworkspace

import (
	"context"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestFirebirdNativeObjectTriggerDeclarationSnapshots(t *testing.T) {
	f, c, provider := firebirdObjectSetup(t)
	ctx := context.Background()
	current, err := provider.OpenManaged(ctx, 11020, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	q, err := current.ReserveQuery(11020)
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
	longBody := "AS\nBEGIN\n" + strings.Repeat("/* 原始 猫 */\n", 520) + "NEW.ID=5;\nEND"
	for _, sql := range []string{
		`CREATE TABLE " UI110"(ID INTEGER)`,
		`CREATE TRIGGER " UI.Trigger110" FOR " UI110" INACTIVE AFTER DELETE OR INSERT POSITION 7 SQL SECURITY INVOKER AS BEGIN END`,
		`CREATE TRIGGER "UI.DDL110" INACTIVE AFTER ANY DDL STATEMENT POSITION 5 AS BEGIN END`,
		`CREATE TRIGGER "UI.Long110" FOR " UI110" INACTIVE BEFORE INSERT POSITION 8 ` + longBody,
	} {
		execute(sql)
	}
	read := func(name string) contract.DBObject {
		t.Helper()
		objects, e := current.Browse(ctx, current.Namespace(""))
		if e != nil {
			t.Fatal(e)
		}
		for _, o := range objects {
			if o.Ref.Kind == "trigger" && o.Name == name {
				return o
			}
		}
		t.Fatal("missing native trigger", name)
		return contract.DBObject{}
	}
	s := New(Dependencies{})
	defer s.CloseAll()
	object := read(" UI.Trigger110")
	if object.ParentObject != current.Namespace("").Object("table", " UI110") || object.ProgramSource.ReconstructedDDL == nil {
		t.Fatal("trigger owner or declaration lost")
	}
	expected := *object.ProgramSource.ReconstructedDDL
	d := s.OpenProgram(110, 11020, c.Database, object)
	if d == nil {
		t.Fatal("qualified trigger rejected")
	}
	*object.ProgramSource.ReconstructedDDL = "host replacement"
	snapshot := d.ProgramData()
	*snapshot.ProgramSource.ReconstructedDDL = "snapshot replacement"
	if *d.ProgramData().ProgramSource.ReconstructedDDL != expected {
		t.Fatal("trigger declaration shared")
	}
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, d) }, 1180, 720)
	for _, lang := range []string{"en", "zh-Hans"} {
		locale = lang
		tt.Frame()
		if err = tt.Click(locales.Text("显示重建的对象定义")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		for _, line := range []string{`CREATE TRIGGER " UI.Trigger110" FOR " UI110"`, `INACTIVE AFTER DELETE OR INSERT POSITION 7`, `SQL SECURITY INVOKER`} {
			if !tt.HasText(line) {
				t.Fatal("native trigger options not presented", lang, line)
			}
		}
		file, e := os.Create(filepath.Join(f.Directory, lang+"-firebird-trigger-ddl110.png"))
		if e != nil {
			t.Fatal(e)
		}
		e = png.Encode(file, tt.Image())
		file.Close()
		if e != nil {
			t.Fatal(e)
		}
		if err = tt.Click(locales.Text("显示重建的对象定义")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	ddlDoc := s.OpenProgram(111, 11020, c.Database, read("UI.DDL110"))
	if ddlDoc == nil || !strings.Contains(*ddlDoc.ProgramData().ProgramSource.ReconstructedDDL, "INACTIVE AFTER ANY DDL STATEMENT POSITION 5") {
		t.Fatal("64bit DDL event lost")
	}
	longDoc := s.OpenProgram(112, 11020, c.Database, read("UI.Long110"))
	if longDoc == nil || *longDoc.ProgramData().ProgramSource.Body != longBody {
		t.Fatal("complete trigger source changed")
	}
	longTester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, longDoc) }, 1180, 720)
	longTester.Frame()
	if err = longTester.Click(locales.Text("显示重建的对象定义")); err != nil {
		t.Fatal(err)
	}
	longTester.Frame()
	if longTester.HasText("NEW.ID=5;") || !longTester.HasText(locales.Text("… (定义过长，仅展示前 500 行)")) || !strings.HasSuffix(*longDoc.ProgramData().ProgramSource.ReconstructedDDL, longBody) {
		t.Fatal("bounded display changed complete trigger")
	}
	execute(`ALTER TRIGGER " UI.Trigger110" ACTIVE POSITION 12; SELECT 1 FROM RDB$DATABASE;`)
	if *d.ProgramData().ProgramSource.ReconstructedDDL != expected {
		t.Fatal("cached options changed without explicit refresh")
	}
	fresh := read(" UI.Trigger110")
	if !d.Update(fresh) || !strings.Contains(*d.ProgramData().ProgramSource.ReconstructedDDL, "ACTIVE AFTER DELETE OR INSERT POSITION 12") {
		t.Fatal("explicit refreshed trigger options missing")
	}
	foreign := fresh
	foreign.Ref.ProfileID++
	if d.Update(foreign) {
		t.Fatal("foreign trigger accepted")
	}
	if err = current.Close(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(*d.ProgramData().ProgramSource.ReconstructedDDL, "POSITION 12") {
		t.Fatal("disconnect lost trigger declaration")
	}
	s.CloseAll()
	s.CloseAll()
	tt.Frame()
	if d.ProgramData().ProgramSource != nil || longDoc.ProgramData().ProgramSource != nil || ddlDoc.ProgramData().ProgramSource != nil {
		t.Fatal("close retained trigger source")
	}
	raw, _ := json.Marshal(map[string]any{"native_desktop": false, "bilingual_trigger_declaration": true, "exact_parent_and_identity": true, "deep_copy": true, "ddl_64bit_mask": true, "complete_body_ddl": true, "display_bounded500": true, "native_alter_options_script": true, "explicit_refresh": true, "foreign_rejected": true, "disconnect_retains": true, "close_releases": true})
	if err = os.WriteFile(filepath.Join(f.Directory, "object-trigger-ddl110.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
