package objectworkspace

import (
	"context"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestFirebirdNativeObjectSequenceSnapshots(t *testing.T) {
	f, c, provider := firebirdObjectSetup(t)
	ctx := context.Background()
	current, err := provider.OpenManaged(ctx, 10720, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	q, err := current.ReserveQuery(10720)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	execute := func(sql string) {
		t.Helper()
		if _, err := q.Execute(ctx, c.Database, sql); err != nil {
			t.Fatal(err)
		}
	}
	execute(`CREATE SEQUENCE " UI.sequence107" START WITH 9223372036854775805 INCREMENT BY -7`)
	execute(`CREATE SEQUENCE "UI.sequence107" START WITH -123 INCREMENT BY -2`)
	read := func(name string) contract.DBObject {
		t.Helper()
		objects, e := current.Browse(ctx, current.Namespace(""))
		if e != nil {
			t.Fatal(e)
		}
		for _, o := range objects {
			if o.Ref.Kind == "sequence" && o.Name == name {
				return o
			}
		}
		t.Fatal("missing exact sequence", name)
		return contract.DBObject{}
	}
	object := read(" UI.sequence107")
	s := New(Dependencies{})
	defer s.CloseAll()
	d := s.OpenProgram(107, 10720, c.Database, object)
	if d == nil || d.Object() != object.Ref {
		t.Fatal("exact native identity lost")
	}
	object.Sequence.Start = 1
	copy := d.ProgramData()
	copy.Sequence.Unavailable = 0
	if d.ProgramData().Sequence.Start != 9223372036854775805 || d.ProgramData().Sequence.Unavailable == 0 {
		t.Fatal("document snapshot mutated")
	}
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	tester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, d) }, 1120, 680)
	for _, lang := range []string{"en", "zh-Hans"} {
		locale = lang
		tester.Frame()
		for _, text := range []string{"9223372036854775805", "-7", `CREATE SEQUENCE " UI.sequence107" START WITH 9223372036854775805 INCREMENT BY -7;`, locales.Text("序列定义（根据服务器目录参数重建）")} {
			if !tester.HasText(text) {
				t.Fatal("native sequence presentation", lang, text)
			}
		}
		for _, label := range []string{"序列最小值", "序列最大值", "序列缓存", "序列循环"} {
			if tester.HasText(locales.Text(label)) {
				t.Fatal("invented Firebird attribute", label)
			}
		}
		file, e := os.Create(filepath.Join(f.Directory, lang+"-firebird-sequence107.png"))
		if e != nil {
			t.Fatal(e)
		}
		e = png.Encode(file, tester.Image())
		file.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
	execute(`SELECT NEXT VALUE FOR " UI.sequence107" FROM RDB$DATABASE`)
	if !d.Update(read(" UI.sequence107")) || d.ProgramData().Sequence.Start != 9223372036854775805 {
		t.Fatal("live value replaced start")
	}
	if d.Update(read("UI.sequence107")) {
		t.Fatal("trimmed alias replaced definition")
	}
	foreign := read(" UI.sequence107")
	foreign.Ref.ProfileID++
	if d.Update(foreign) {
		t.Fatal("foreign profile replaced definition")
	}
	execute(`ALTER SEQUENCE " UI.sequence107" INCREMENT BY -13`)
	if d.ProgramData().Sequence.Increment != -7 {
		t.Fatal("cached definition changed without refresh")
	}
	if !d.Update(read(" UI.sequence107")) || d.ProgramData().Sequence.Increment != -13 {
		t.Fatal("explicit source refresh")
	}
	if err = current.Close(); err != nil {
		t.Fatal(err)
	}
	if d.ProgramData().Sequence.Increment != -13 {
		t.Fatal("disconnect discarded original source")
	}
	s.Close(d)
	s.Close(d)
	tester.Frame()
	if d.ProgramData().Sequence != nil || tester.HasText("9223372036854775805") || d.Update(object) {
		t.Fatal("closed source survived")
	}
	raw, _ := json.Marshal(map[string]any{"native_desktop": false, "bilingual_exact_sequence": true, "unavailable_attributes_omitted": true, "copied_original_snapshot": true, "foreign_alias_rejected": true, "explicit_refresh": true, "disconnect_retains_snapshot": true, "close_releases": true})
	if err = os.WriteFile(filepath.Join(f.Directory, "object-sequence107.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
