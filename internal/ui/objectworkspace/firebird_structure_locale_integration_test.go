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
	"github.com/nyakang/nyadb/locales"
)

func TestFirebirdNativeObjectStructureLocale(t *testing.T) {
	f, c, provider := firebirdObjectSetup(t)
	c.Database = os.Getenv("NYADB_FIREBIRD_DIALECT1_DATABASE")
	if c.Database == "" {
		t.Fatal("owned dialect1 database missing")
	}
	c.SQLDialect = 1
	ctx := context.Background()
	current, err := provider.OpenManaged(ctx, 11920, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	q, err := current.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	for _, sql := range []string{`CREATE TABLE LEGACY_UI119(N NUMERIC(15,2),STAMP DATE,CHECK(N>=0))`, `COMMENT ON TABLE LEGACY_UI119 IS 'original legacy 猫'`} {
		if _, err = q.Execute(ctx, c.Database, sql); err != nil {
			t.Fatal(err)
		}
	}
	s := New(Dependencies{Session: func() Session { return Session{ProfileID: 11920, Generation: 1, Connected: true} }, MetadataFor: func(id int64) (contract.MetadataProvider, error) {
		if id != 11920 {
			return nil, contract.ErrUnsupported
		}
		return current, nil
	}})
	defer s.CloseAll()
	d := s.OpenQualifiedStructure(11920, current.Namespace("").Object("table", "LEGACY_UI119"), "表")
	d.columns.Columns = ui.TableLayout{Order: []string{"类型", "名称"}, Widths: map[string]float32{"类型": 200}}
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
		for _, page := range []int{0, 1, 2, 4} {
			d.page = page
			tt.Frame()
			tt.Frame()
			if page == 0 {
				for _, label := range []string{"名称", "类型", "长度", "小数点", "不是 null", "虚拟", "键", "默认值", "注释"} {
					if !tt.HasText(locales.Text(label)) {
						t.Fatal("localized native structure header missing", lang, label)
					}
				}
				if !tt.HasText(locales.Text("自动递增：") + locales.Text("否")) {
					t.Fatal("localized native property value missing", lang)
				}
				typeBox, typeOK := tt.Find(locales.Text("类型"))
				nameBox, nameOK := tt.Find(locales.Text("名称"))
				if !typeOK || !nameOK || nameBox.X-typeBox.X < 190 || nameBox.X-typeBox.X > 210 {
					t.Fatal("original field order/width lost after locale change", lang, typeBox, nameBox)
				}
			}
			if page == 1 || page == 2 {
				if page == 2 && !tt.HasText(locales.Text("此表没有外键")) {
					t.Fatal("localized foreign-key empty state missing", lang)
				}
				labels := []string{"名称", "字段", "类型", "方法"}
				if page == 2 {
					labels = []string{"名称", "字段", "被引用的数据库", "被引用的表", "被引用的字段", "删除时", "更新时"}
				}
				for _, label := range labels {
					if !tt.HasText(locales.Text(label)) {
						t.Fatal("localized empty native structure header missing", lang, page, label)
					}
				}
			}
			file, e := os.Create(filepath.Join(f.Directory, lang+"-firebird-structure-locale119-"+strconv.Itoa(page)+".png"))
			if e != nil {
				t.Fatal(e)
			}
			e = png.Encode(file, tt.Image())
			file.Close()
			if e != nil {
				t.Fatal(e)
			}
			if page == 0 && (!tt.HasText("NUMERIC") || !tt.HasText("18") || !tt.HasText("2") || !tt.HasText("TIMESTAMP")) || page == 4 && (!tt.HasText("CHECK(N>=0)") || !tt.HasText("COMMENT ON TABLE \"LEGACY_UI119\" IS 'original legacy 猫'")) {
				t.Fatalf("original legacy fields/source missing %s %d: %#v", lang, page, d.data.Columns)
			}
		}
	}
	raw, _ := json.Marshal(map[string]any{"native_desktop": false, "native_database_dialect": 1, "bilingual_original_fields_check_comment": true, "lossy_table_ddl_absent": true, "localized_headers_and_boolean_values": true, "existing_column_layout_preserved": true, "empty_index_foreign_headers_localized": true})
	if err = os.WriteFile(filepath.Join(f.Directory, "object-structure-locale119.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
