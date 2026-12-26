package objectworkspace

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/schemaddl"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

// KWDB table design deliberately exposes the small, safe subset supported by
// the native KWDB planner. Existing declarations stay read-only. New tables
// may add columns, and existing tables may stage one nullable column at a time.
func (s *State) kwdbSchemaFields(c *ui.Context, d *Document, locked bool) {
	x := d.schemaDesign
	if x.original.Schema.Exists {
		ui.Text(c, locales.Text("KWDB 现有字段只读；每次只能添加一个可空字段或单独修改表名。"))
	} else {
		ui.Text(c, locales.Text("KWDB 新表支持 INT、INT8、BOOL、BYTES、时间、DECIMAL 和 VARCHAR 等字段类型，可为新字段声明 NOT NULL 或单个主键。"))
	}
	ui.Row(c).Gap(8).Children(func() {
		if ui.Button(c, locales.Text("字段")).Clicked() {
			x.page = 0
		}
		if ui.Button(c, locales.Text("原始 DDL")).Clicked() {
			x.page = 5
		}
		if x.owner != nil && ui.Button(c, locales.Text("原始结构回执")).Clicked() {
			x.page = 6
		}
	})
	if x.page == 5 {
		raw := x.original.Schema.DDL
		ui.TextArea(c, &raw).Label(locales.Text("原始 DDL")).ReadOnly(true).Grow(1)
		return
	}
	if x.page == 6 && x.owner != nil {
		s.schemaReceiptView(c, x.owner)
		return
	}
	x.page = 0
	s.schemaDesignInput(c, d, "表名称", &x.draft.Name, locked)
	canAdd := !locked && (!x.original.Schema.Exists || !x.dirty())
	if ui.Button(c, locales.Text("添加字段")).Disabled(!canAdd).Clicked() {
		x.nextID++
		name := "field_1"
		for n := 1; ; n++ {
			name = fmt.Sprintf("field_%d", n)
			used := false
			for _, clause := range x.draft.Columns() {
				if strings.EqualFold(clause.Name, name) {
					used = true
					break
				}
			}
			if !used {
				break
			}
		}
		x.draft.Clauses = append(x.draft.Clauses, schemaddl.Clause{ID: fmt.Sprintf("new:%d", x.nextID), Kind: "column", Name: name, SQL: "TEXT"})
	}
	remove := -1
	ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
		ui.Column(c).Gap(8).Children(func() {
			for i := range x.draft.Clauses {
				clause := &x.draft.Clauses[i]
				fresh := strings.HasPrefix(clause.ID, "new:")
				ui.Row(c.Key(clause.ID)).Gap(8).AlignItems(ui.Center).Children(func() {
					theme.Field(c, locales.Text("字段名称"), func() {
						ui.TextInput(c, &clause.Name).Label(fmt.Sprintf(locales.Text("KWDB 字段名称 %d"), i+1)).ReadOnly(locked || !fresh).FillWidth()
					}).Grow(1)
					theme.Field(c, locales.Text("字段类型"), func() {
						types := []string{"TEXT", "INT", "INT8", "BOOL", "BYTES", "TIMESTAMP", "TIMESTAMPTZ", "DECIMAL(10,2)", "VARCHAR(255)"}
						if !x.original.Schema.Exists {
							types = append(types, "TEXT NOT NULL", "INT8 PRIMARY KEY")
						}
						if fresh {
							ui.Select(c, &clause.SQL, types).Label(fmt.Sprintf(locales.Text("KWDB 字段类型 %d"), i+1)).Disabled(locked).FillWidth()
						} else {
							ui.Text(c, clause.SQL)
						}
					}).Width(230)
					if ui.Button(c, locales.Text("删除 KWDB 字段")).Label(fmt.Sprintf(locales.Text("删除 KWDB 字段 %s"), clause.Name)).Disabled(locked || !fresh || x.original.Schema.Exists && x.dirty()).Clicked() {
						remove = i
					}
				})
			}
		})
	})
	if remove >= 0 {
		x.draft.Clauses = append(x.draft.Clauses[:remove], x.draft.Clauses[remove+1:]...)
	}
}
