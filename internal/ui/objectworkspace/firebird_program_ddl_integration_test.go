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

func TestFirebirdNativeObjectProgramDDLBoundedSnapshots(t *testing.T) {
	f, c, provider := firebirdObjectSetup(t)
	ctx := context.Background()
	current, err := provider.OpenManaged(ctx, 10920, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	q, err := current.ReserveQuery(10920)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	execute := func(sql string) {
		t.Helper()
		if _, e := q.Execute(ctx, c.Database, sql); e != nil {
			t.Fatal(e)
		}
	}
	longBody := "BEGIN\n" + strings.Repeat("/* 原始 猫 */\n", 520) + "RETURN 12;\nEND"
	for _, sql := range []string{
		`CREATE FUNCTION "Ui.F109"("value" VARCHAR(12) CHARACTER SET UTF8 COLLATE UNICODE_CI_AI DEFAULT '猫') RETURNS VARCHAR(20) CHARACTER SET UTF8 DETERMINISTIC SQL SECURITY INVOKER AS BEGIN RETURN "value" || '109'; END`,
		`CREATE FUNCTION "UiLong109" RETURNS INTEGER AS ` + longBody,
		`DECLARE EXTERNAL FUNCTION "UiExternal109" INTEGER RETURNS INTEGER BY VALUE ENTRY_POINT 'nyadb_missing' MODULE_NAME 'nyadb_missing'`,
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
			if o.Ref.Kind == "function" && o.Name == name {
				return o
			}
		}
		t.Fatal("missing exact native function", name)
		return contract.DBObject{}
	}
	original := read(`"Ui.F109"`)
	if original.ProgramSource == nil || original.ProgramSource.ReconstructedDDL == nil {
		t.Fatal("missing native declaration")
	}
	fullDDL := *original.ProgramSource.ReconstructedDDL
	s := New(Dependencies{})
	defer s.CloseAll()
	d := s.OpenProgram(109, 10920, c.Database, original)
	if d == nil {
		t.Fatal("original document rejected")
	}
	*original.ProgramSource.ReconstructedDDL = "host replacement"
	snapshot := d.ProgramData()
	*snapshot.ProgramSource.ReconstructedDDL = "returned snapshot replacement"
	if *d.ProgramData().ProgramSource.ReconstructedDDL != fullDDL {
		t.Fatal("mutable declaration pointer")
	}
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, d) }, 1180, 720)
	for _, lang := range []string{"en", "zh-Hans"} {
		locale = lang
		tt.Frame()
		if !tt.HasText(locales.Text("服务器保存的源文本")) || tt.HasText(`CREATE FUNCTION "Ui.F109" (`) {
			t.Fatal("initial stored source mislabeled")
		}
		if err = tt.Click(locales.Text("显示重建的对象定义")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		for _, line := range []string{locales.Text("对象定义（根据服务器目录重建）"), `CREATE FUNCTION "Ui.F109" (`, `DETERMINISTIC`, `SQL SECURITY INVOKER`} {
			if !tt.HasText(line) {
				t.Fatal("complete native declaration not presented", lang, line)
			}
		}
		if tt.HasText(locales.Text("服务器保存的源文本")) {
			t.Fatal("source and declaration combined")
		}
		file, e := os.Create(filepath.Join(f.Directory, lang+"-firebird-program-ddl109.png"))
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
	longDoc := s.OpenProgram(110, 10920, c.Database, read(`"UiLong109"`))
	if longDoc == nil || !strings.HasSuffix(*longDoc.ProgramData().ProgramSource.ReconstructedDDL, longBody) {
		t.Fatal("full long declaration lost")
	}
	longTester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, longDoc) }, 1180, 720)
	longTester.Frame()
	if err = longTester.Click(locales.Text("显示重建的对象定义")); err != nil {
		t.Fatal(err)
	}
	longTester.Frame()
	if longTester.HasText("RETURN 12;") || !longTester.HasText(locales.Text("… (定义过长，仅展示前 500 行)")) || *longDoc.ProgramData().ProgramSource.Body != longBody {
		t.Fatal("bounded declaration altered full source")
	}
	external := s.OpenProgram(111, 10920, c.Database, read(`"UiExternal109"`))
	extTester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, external) }, 1180, 720)
	extTester.Frame()
	if external.ProgramData().ProgramSource.ReconstructedDDL != nil || extTester.HasText(locales.Text("显示重建的对象定义")) {
		t.Fatal("fabricated external declaration")
	}
	execute(`ALTER FUNCTION "Ui.F109"("value" VARCHAR(12) CHARACTER SET UTF8 COLLATE UNICODE_CI_AI DEFAULT 'new') RETURNS VARCHAR(20) CHARACTER SET UTF8 DETERMINISTIC SQL SECURITY INVOKER AS BEGIN RETURN "value" || '109'; END`)
	if *d.ProgramData().ProgramSource.ReconstructedDDL != fullDDL {
		t.Fatal("cached declaration replaced without refresh")
	}
	fresh := read(`"Ui.F109"`)
	if !d.Update(fresh) || !strings.Contains(*d.ProgramData().ProgramSource.ReconstructedDDL, "DEFAULT 'new'") {
		t.Fatal("explicit fresh declaration missing")
	}
	foreign := fresh
	foreign.Ref.ProfileID++
	if d.Update(foreign) {
		t.Fatal("foreign declaration accepted")
	}
	if err = current.Close(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(*d.ProgramData().ProgramSource.ReconstructedDDL, "DEFAULT 'new'") {
		t.Fatal("disconnect lost declaration")
	}
	s.CloseAll()
	s.CloseAll()
	tt.Frame()
	if d.ProgramData().ProgramSource != nil || longDoc.ProgramData().ProgramSource != nil || external.ProgramData().ProgramSource != nil {
		t.Fatal("close retained declaration")
	}
	raw, _ := json.Marshal(map[string]any{"native_desktop": false, "bilingual_declaration_toggle": true, "stored_source_separate": true, "deep_copy": true, "complete_body_and_ddl_retained": true, "display_bounded_500": true, "external_unavailable": true, "explicit_refresh": true, "foreign_rejected": true, "disconnect_retains": true, "close_releases": true})
	if err = os.WriteFile(filepath.Join(f.Directory, "object-program-ddl109.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
