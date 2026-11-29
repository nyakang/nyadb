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
	"github.com/nyakang/nyadb/locales"
)

func TestFirebirdNativeObjectPackageViewCreationSnapshots(t *testing.T) {
	f, c, provider := firebirdObjectSetup(t)
	ctx := context.Background()
	current, err := provider.OpenManaged(ctx, 11120, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	q, err := current.ReserveQuery(11120)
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
	header := `BEGIN FUNCTION "F" RETURNS INTEGER; END`
	body := `BEGIN FUNCTION "F" RETURNS INTEGER AS BEGIN RETURN 7;END END`
	longBody := "BEGIN\n" + strings.Repeat("/* 原始 猫 */\n", 520) + `FUNCTION "F" RETURNS INTEGER AS BEGIN RETURN 8;END END`
	for _, sql := range []string{
		`CREATE TABLE "UiTable111"("ID" INTEGER,"Text" VARCHAR(20) CHARACTER SET UTF8)`,
		`CREATE VIEW " Ui.View111"(" Alias111"," 文本111") AS SELECT "ID","Text" FROM "UiTable111" WHERE "ID">0 WITH CHECK OPTION`,
		`CREATE PACKAGE " Ui.Package111" SQL SECURITY INVOKER AS ` + header,
		`CREATE PACKAGE BODY " Ui.Package111" AS ` + body,
		`CREATE PACKAGE "UiHeader111" AS ` + header,
		`CREATE PACKAGE "UiLong111" AS ` + header,
		`CREATE PACKAGE BODY "UiLong111" AS ` + longBody,
	} {
		execute(sql)
	}
	read := func(kind, name string) contract.DBObject {
		t.Helper()
		objects, e := current.Browse(ctx, current.Namespace(""))
		if e != nil {
			t.Fatal(e)
		}
		for _, o := range objects {
			if o.Ref.Kind == kind && o.Name == name {
				return o
			}
		}
		t.Fatal("missing native object", kind, name)
		return contract.DBObject{}
	}
	active := Session{ProfileID: 11120, Generation: 1, Connected: true}
	s := New(Dependencies{Session: func() Session { return active }, MetadataFor: func(id int64) (contract.MetadataProvider, error) {
		if id != 11120 {
			return nil, contract.ErrUnsupported
		}
		return current, nil
	}})
	defer s.CloseAll()
	original := read("package", " Ui.Package111")
	pack := s.OpenProgram(111, 11120, c.Database, original)
	if pack == nil || pack.ProgramData().ProgramSource.ReconstructedDDL == nil {
		t.Fatal("missing compound package creation")
	}
	full := *pack.ProgramData().ProgramSource.ReconstructedDDL
	*original.ProgramSource.ReconstructedDDL = "host replacement"
	snapshot := pack.ProgramData()
	*snapshot.ProgramSource.ReconstructedDDL = "snapshot replacement"
	if *pack.ProgramData().ProgramSource.ReconstructedDDL != full {
		t.Fatal("mutable package script")
	}
	member := s.OpenProgram(112, 11120, c.Database, read("function", `" Ui.Package111"."F"`))
	if member == nil || member.ProgramData().ProgramSource.ReconstructedDDL != nil || member.ProgramData().ProgramSource.Owner != original.Ref {
		t.Fatal("member advertised as independent package creation")
	}
	missing := s.OpenProgram(113, 11120, c.Database, read("package", "UiHeader111"))
	if missing == nil || missing.ProgramData().ProgramSource.Body != nil || strings.Contains(*missing.ProgramData().ProgramSource.ReconstructedDDL, "CREATE PACKAGE BODY") {
		t.Fatal("missing package body fabricated")
	}
	long := s.OpenProgram(114, 11120, c.Database, read("package", "UiLong111"))
	if long == nil || *long.ProgramData().ProgramSource.Body != longBody {
		t.Fatal("full package body lost")
	}
	view := s.OpenQualifiedStructure(11120, current.Namespace("").Object("view", " Ui.View111"), "视图")
	wait := func(done func() bool) {
		t.Helper()
		until := time.Now().Add(30 * time.Second)
		for !done() && time.Now().Before(until) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if !done() {
			t.Fatal("original view metadata did not settle")
		}
	}
	s.Load(view, nil, false)
	wait(func() bool { return !view.loading })
	if view.err != "" || view.data == nil {
		t.Fatal("native view source", view.err)
	}
	view.page = 4
	query := ""
	ddl := ""
	for _, d := range view.data.Definitions {
		if d.Kind == "VIEW QUERY" {
			query = d.SQL
		}
		if d.Kind == "VIEW DDL" {
			ddl = d.SQL
		}
	}
	if !strings.Contains(ddl, `" Alias111"`) || !strings.HasSuffix(ddl, query) || !strings.Contains(query, "WITH CHECK OPTION") {
		t.Fatal("view aliases or check source lost")
	}
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	packageTester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, pack) }, 1180, 720)
	viewTester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, view) }, 1280, 800)
	capture := func(tester *ui.Tester, name string) {
		t.Helper()
		file, e := os.Create(filepath.Join(f.Directory, name))
		if e != nil {
			t.Fatal(e)
		}
		e = png.Encode(file, tester.Image())
		file.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
	for _, lang := range []string{"en", "zh-Hans"} {
		locale = lang
		packageTester.Frame()
		if err = packageTester.Click(locales.Text("显示重建的对象定义")); err != nil {
			t.Fatal(err)
		}
		packageTester.Frame()
		for _, line := range []string{`CREATE PACKAGE " Ui.Package111"`, `CREATE PACKAGE BODY " Ui.Package111"`, header, body, "SQL SECURITY INVOKER"} {
			if !packageTester.HasText(line) {
				t.Fatal("compound package presentation", lang, line)
			}
		}
		capture(packageTester, lang+"-firebird-package-ddl111.png")
		if err = packageTester.Click(locales.Text("显示重建的对象定义")); err != nil {
			t.Fatal(err)
		}
		packageTester.Frame()
		viewTester.Frame()
		if !viewTester.HasText(ddl) || !viewTester.HasText(query) {
			t.Fatal("view original query and declaration", lang)
		}
		capture(viewTester, lang+"-firebird-view-ddl111.png")
	}
	longTester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, long) }, 1180, 720)
	longTester.Frame()
	if err = longTester.Click(locales.Text("显示重建的对象定义")); err != nil {
		t.Fatal(err)
	}
	longTester.Frame()
	if longTester.HasText(`FUNCTION "F" RETURNS INTEGER AS BEGIN RETURN 8;END END`) || !longTester.HasText(locales.Text("… (定义过长，仅展示前 500 行)")) || !strings.HasSuffix(*long.ProgramData().ProgramSource.ReconstructedDDL, longBody) {
		t.Fatal("bounded package creation altered full body")
	}
	cached := view.data
	s.Load(view, nil, true)
	active.ProfileID = 11121
	until := time.Now().Add(30 * time.Second)
	for len(view.results) == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	s.Consume(ui.Services{})
	if len(view.results) == 0 || !view.loading || view.data != cached {
		t.Fatal("parked view source consumed by foreign profile")
	}
	active.ProfileID = 11120
	wait(func() bool { return !view.loading })
	execute(`ALTER VIEW " Ui.View111"(" Changed111"," 文本111") AS SELECT "ID","Text" FROM "UiTable111" WHERE "ID">5 WITH CHECK OPTION`)
	cached = view.data
	s.Load(view, nil, true)
	active.Generation++
	wait(func() bool { return !view.loading })
	if view.data != cached || view.err == "" {
		t.Fatal("retired view source replaced cache")
	}
	s.Load(view, nil, true)
	wait(func() bool { return !view.loading })
	if view.err != "" || view.data == nil {
		t.Fatal("fresh view source", view.err)
	}
	changed := false
	for _, d := range view.data.Definitions {
		if d.Kind == "VIEW DDL" {
			changed = strings.Contains(d.SQL, `" Changed111"`) && strings.Contains(d.SQL, ">5 WITH CHECK OPTION")
		}
	}
	if !changed {
		t.Fatal("view explicit fresh aliases/source missing")
	}
	execute(`RECREATE PACKAGE BODY " Ui.Package111" AS BEGIN FUNCTION "F" RETURNS INTEGER AS BEGIN RETURN 17;END END`)
	if *pack.ProgramData().ProgramSource.ReconstructedDDL != full {
		t.Fatal("package cache changed without refresh")
	}
	if !pack.Update(read("package", " Ui.Package111")) || !strings.Contains(*pack.ProgramData().ProgramSource.ReconstructedDDL, "RETURN 17") {
		t.Fatal("fresh package body missing")
	}
	cached = view.data
	s.Load(view, nil, true)
	s.Cancel(view)
	if view.loading || view.data != cached {
		t.Fatal("cancel lost original view sources")
	}
	if err = current.Close(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(*pack.ProgramData().ProgramSource.ReconstructedDDL, "RETURN 17") {
		t.Fatal("disconnect lost package creation")
	}
	s.CloseAll()
	s.CloseAll()
	if pack.ProgramData().ProgramSource != nil || member.ProgramData().ProgramSource != nil || view.data != nil || view.results != nil {
		t.Fatal("close retained source work")
	}
	raw, _ := json.Marshal(map[string]any{"native_desktop": false, "bilingual_package_and_view": true, "compound_package_creation": true, "member_creation_unavailable": true, "header_only_absence": true, "full_package_source": true, "bounded_package_display500": true, "view_exact_aliases_check": true, "parked_original_profile": true, "stale_generation_preserves_cache": true, "explicit_refresh": true, "cancel_retains_cache": true, "disconnect_retains_package": true, "close_releases": true})
	if err = os.WriteFile(filepath.Join(f.Directory, "object-package-view111.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
