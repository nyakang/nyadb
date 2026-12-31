package objectworkspace

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"

	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (d *programDocument) View(c *ui.Context) {
	if d == nil || d.closed {
		return
	}
	palette := theme.Colors(c)
	obj := d.data
	if obj.Engine == "Manticore Search" {
		d.manticoreFunctionView(c)
		return
	}
	if obj.Engine == "Neo4j" {
		d.graphDefinitionView(c)
		return
	}
	ui.Column(c).Fill().Background(palette.App).Children(func() {
		ui.Row(c).Height(theme.RowHeight(c, theme.CommandBarHeight)).Padding(3, 8).Gap(8).AlignItems(ui.Center).
			Background(palette.Header).Children(func() {
			icon := "function"
			if obj.Kind == "序列" {
				icon = "refresh"
			}
			theme.Icon(c, icon, 14, palette.Muted)
			ui.Text(c, d.database+" / "+obj.Name).FontSize(theme.Font(c, 12)).Grow(1).MinWidth(0).SingleLine()
			ui.Text(c, locales.Text(obj.Kind)+" · "+locales.Text("只读")).TextColor(palette.Muted).FontSize(theme.Font(c, 11))
		})
		ui.ScrollBoth(c).Grow(1).Children(func() {
			ui.Column(c).Padding(12, 14).Gap(7).MinWidth(480).Children(func() {
				for _, field := range programProperties(obj) {
					if field.value == "" {
						continue
					}
					f := field
					ui.Row(c).AlignItems(ui.Start).Gap(12).Children(func() {
						ui.Text(c, locales.Text(f.label)).Width(115).FontSize(theme.Font(c, 11)).TextColor(palette.Muted)
						ui.Text(c, f.value).FontSize(theme.Font(c, 12)).Grow(1).MinWidth(0)
					})
				}
				if obj.ProgramSource != nil {
					if obj.ProgramSource.ReconstructedDDL != nil {
						ui.Checkbox(c, &d.showReconstructed, locales.Text("显示重建的对象定义"))
						if d.showReconstructed {
							ui.Text(c, locales.Text("对象定义（根据服务器目录重建）")).FontSize(theme.Font(c, 12)).Bold()
							for _, line := range definitionLines(*obj.ProgramSource.ReconstructedDDL) {
								ui.Text(c, line).FontSize(theme.Font(c, 11))
							}
							return
						}
					}
					storedProgramSourceView(c, obj.ProgramSource)
					return
				}
				label := "对象定义（由服务器返回）"
				if obj.Kind == "序列" && obj.Sequence != nil && !obj.Sequence.DefinitionFromServer {
					label = "序列定义（根据服务器目录参数重建）"
				}
				ui.Text(c, locales.Text(label)).FontSize(theme.Font(c, 12)).Bold()
				for _, line := range definitionLines(obj.Definition) {
					ui.Text(c, line).FontSize(theme.Font(c, 11))
				}
			})
		})
	})
}

func programProperties(obj contract.DBObject) []struct{ label, value string } {
	fields := []struct{ label, value string }{
		{"类型", locales.Text(obj.Kind)}, {"名称", obj.Name}, {"定义者", obj.Definer},
		{"参数", obj.Parameters}, {"返回类型", obj.ReturnType},
		{"SQL SECURITY", obj.SQLSecurity}, {"状态", obj.Status},
		{"调度", obj.Schedule}, {"开始时间", obj.Starts}, {"结束时间", obj.Ends},
		{"ON COMPLETION", obj.OnCompletion},
		{"创建时间", obj.CreatedAt}, {"修改时间", obj.ModifiedAt}, {"注释", obj.Comment},
	}
	if seq := obj.Sequence; seq != nil {
		number := func(v int64, wide string) string {
			if wide != "" {
				return wide
			}
			return strconv.FormatInt(v, 10)
		}
		fields = append(fields, []struct{ label, value string }{
			{"序列类型", seq.DataType}, {"序列起点", number(seq.Start, seq.WideStart)},
			{"序列步长", number(seq.Increment, seq.WideIncrement)},
		}...)
		for _, setting := range []struct {
			flag         contract.SequenceAttributes
			label, value string
		}{
			{contract.SequenceMinimum, "序列最小值", number(seq.Min, seq.WideMin)},
			{contract.SequenceMaximum, "序列最大值", number(seq.Max, seq.WideMax)},
			{contract.SequenceCache, "序列缓存", number(seq.Cache, seq.WideCache)},
		} {
			if seq.Unavailable&setting.flag == 0 {
				fields = append(fields, struct{ label, value string }{setting.label, setting.value})
			}
		}
		if seq.Unavailable&contract.SequenceCycle == 0 {
			cycle := "NO CYCLE"
			if seq.Cycle {
				cycle = "CYCLE"
			}
			fields = append(fields, struct{ label, value string }{"序列循环", cycle})
		}
	}
	return fields
}

// Bound native rows and intermediate slices while retaining the full definition
// in the document snapshot. The final row reports the existing 500-line limit.
func definitionLines(definition string) []string {
	definition = strings.TrimSpace(definition)
	if definition == "" {
		definition = locales.Text("当前账号未获取到定义，可能受到服务器权限限制")
	}
	lines := strings.SplitN(definition, "\n", 501)
	if len(lines) > 500 {
		lines[500] = locales.Text("… (定义过长，仅展示前 500 行)")
	}
	return lines
}

// Graph objects are observations, not SQL structures or executable routines.
func GraphDefinitionKind(kind string) bool {
	switch kind {
	case "图标签", "关系类型", "图索引", "图约束", "图过程", "图函数":
		return true
	}
	return false
}
func (d *programDocument) graphDefinitionView(c *ui.Context) {
	text := d.data.Definition
	var out bytes.Buffer
	if json.Indent(&out, []byte(text), "", "  ") == nil {
		text = out.String()
	}
	ui.Column(c).Fill().Padding(8).Gap(6).Children(func() {
		ui.Text(c, d.database+" / "+d.name+" · "+locales.Text(d.kind)+" · "+locales.Text("只读")).SingleLine()
		ui.Text(c, locales.Text("Neo4j 原生元数据；属性类型为实时推断，查询不会自动执行")).SingleLine()
		ui.ScrollBoth(c).Grow(1).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				for _, line := range definitionLines(text) {
					ui.Text(c, line)
				}
			})
		})
	})
}
