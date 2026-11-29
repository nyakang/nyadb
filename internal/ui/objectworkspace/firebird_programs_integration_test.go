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

func TestFirebirdNativeObjectProgramSourceSnapshots(t *testing.T) {
	f, c, provider := firebirdObjectSetup(t)
	ctx := context.Background()
	current, err := provider.OpenManaged(ctx, 10820, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	q, err := current.ReserveQuery(10820)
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
	header := `BEGIN FUNCTION "F" RETURNS INTEGER; END`
	body := `BEGIN FUNCTION "F" RETURNS INTEGER AS BEGIN RETURN 9; END END`
	long := "BEGIN\n" + strings.Repeat("/* 原始 猫 */\n", 520) + "RETURN 12;\nEND"
	for _, sql := range []string{
		`CREATE PACKAGE "Ui.P108" AS ` + header,
		`CREATE PACKAGE BODY "Ui.P108" AS ` + body,
		`CREATE FUNCTION "Ui.P108.F" RETURNS INTEGER AS ` + long,
		`DECLARE EXTERNAL FUNCTION "UiUDF108" INTEGER RETURNS INTEGER BY VALUE ENTRY_POINT 'nyadb_missing' MODULE_NAME 'nyadb_missing'`,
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
		t.Fatal("missing exact function", name)
		return contract.DBObject{}
	}
	s := New(Dependencies{})
	defer s.CloseAll()
	member := read(`"Ui.P108"."F"`)
	standalone := read(`"Ui.P108.F"`)
	d := s.OpenProgram(108, 10820, c.Database, member)
	if d == nil {
		t.Fatal("qualified member source rejected")
	}
	*member.ProgramSource.Header = "changed host header"
	snapshot := d.ProgramData()
	*snapshot.ProgramSource.Body = "changed host body"
	if *d.ProgramData().ProgramSource.Header != header || *d.ProgramData().ProgramSource.Body != body {
		t.Fatal("mutable source sharing")
	}
	if d.Update(standalone) {
		t.Fatal("literal-dot function replaced package member")
	}
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	tester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, d) }, 1180, 720)
	for _, lang := range []string{"en", "zh-Hans"} {
		locale = lang
		tester.Frame()
		if lang == "en" && (!tester.HasText("Definer") || tester.HasText("定义者")) {
			t.Fatal("definer not localized")
		}
		for _, text := range []string{header, body, locales.Text("服务器保存的源文本"), locales.Text("源文本所属包") + ": Ui.P108", locales.Text("声明源文本"), locales.Text("实现源文本")} {
			if !tester.HasText(text) {
				t.Fatal("stored source presentation", lang, text)
			}
		}
		file, e := os.Create(filepath.Join(f.Directory, lang+"-firebird-program108.png"))
		if e != nil {
			t.Fatal(e)
		}
		e = png.Encode(file, tester.Image())
		file.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
	longDoc := s.OpenProgram(109, 10820, c.Database, standalone)
	if longDoc == nil || *longDoc.ProgramData().ProgramSource.Body != long {
		t.Fatal("full long body missing")
	}
	longTester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, longDoc) }, 1180, 720)
	longTester.Frame()
	if longTester.HasText("RETURN 12;") || !longTester.HasText(locales.Text("… (定义过长，仅展示前 500 行)")) || *longDoc.ProgramData().ProgramSource.Body != long {
		t.Fatal("bounded presentation changed complete source")
	}
	udf := s.OpenProgram(110, 10820, c.Database, read(`"UiUDF108"`))
	if udf == nil {
		t.Fatal("external metadata rejected")
	}
	locale = "en"
	udfTester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, udf) }, 1180, 720)
	udfTester.Frame()
	if !udfTester.HasText("nyadb_missing") || !udfTester.HasText(locales.Text("此对象没有单独保存的源文本")) || udfTester.HasText(locales.Text("当前账号未获取到定义，可能受到服务器权限限制")) {
		t.Fatal("external metadata source misrepresented")
	}
	file, e := os.Create(filepath.Join(f.Directory, "en-firebird-external108.png"))
	if e != nil {
		t.Fatal(e)
	}
	e = png.Encode(file, udfTester.Image())
	file.Close()
	if e != nil {
		t.Fatal(e)
	}
	execute(`RECREATE PACKAGE BODY "Ui.P108" AS BEGIN FUNCTION "F" RETURNS INTEGER AS BEGIN RETURN 19; END END`)
	if *d.ProgramData().ProgramSource.Body != body {
		t.Fatal("cached source changed without refresh")
	}
	if !d.Update(read(`"Ui.P108"."F"`)) || !strings.Contains(*d.ProgramData().ProgramSource.Body, "RETURN 19") {
		t.Fatal("explicit fresh package source")
	}
	foreign := read(`"Ui.P108"."F"`)
	foreign.Ref.ProfileID++
	if d.Update(foreign) {
		t.Fatal("foreign source update")
	}
	if err = current.Close(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(*d.ProgramData().ProgramSource.Body, "RETURN 19") {
		t.Fatal("disconnect lost source snapshot")
	}
	s.CloseAll()
	s.CloseAll()
	tester.Frame()
	if d.ProgramData().ProgramSource != nil || longDoc.ProgramData().ProgramSource != nil || udf.ProgramData().ProgramSource != nil || d.Update(member) {
		t.Fatal("closed source retained")
	}
	raw, _ := json.Marshal(map[string]any{"native_desktop": false, "bilingual_original_package_source": true, "source_owner_explicit": true, "complete_long_body_retained": true, "presentation_bounded_500": true, "external_absence_not_permissions": true, "copied_snapshot": true, "exact_alias_and_foreign_rejected": true, "explicit_refresh": true, "disconnect_retains_source": true, "close_releases": true})
	if err = os.WriteFile(filepath.Join(f.Directory, "object-program108.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
