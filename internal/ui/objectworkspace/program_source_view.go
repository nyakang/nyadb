package objectworkspace

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func storedProgramSourceView(c *ui.Context, source *contract.ProgramSource) {
	ui.Text(c, locales.Text("服务器保存的源文本")).FontSize(theme.Font(c, 12)).Bold()
	if source.Owner.Kind == "package" {
		ui.Text(c, locales.Text("源文本所属包")+": "+source.Owner.Name).FontSize(theme.Font(c, 11))
	}
	for _, property := range []struct{ label, value string }{
		{"执行引擎", source.ExternalEngine}, {"外部模块", source.ExternalModule}, {"入口点", source.ExternalEntryPoint},
	} {
		if property.value != "" {
			theme.Property(c, property.label, property.value)
		}
	}
	if source.Header == nil && source.Body == nil {
		ui.Text(c, locales.Text("此对象没有单独保存的源文本")).FontSize(theme.Font(c, 11))
		return
	}
	// The combined header/body presentation has one 500-line budget. Full
	// immutable source remains available in ProgramData across refresh/close.
	remaining := 500
	for _, section := range []struct {
		label string
		text  *string
	}{
		{"声明源文本", source.Header}, {"实现源文本", source.Body},
	} {
		if section.text == nil {
			continue
		}
		ui.Text(c, locales.Text(section.label)).FontSize(theme.Font(c, 11)).Bold()
		lines := strings.SplitN(*section.text, "\n", remaining+1)
		for _, line := range lines[:min(remaining, len(lines))] {
			ui.Text(c, line).FontSize(theme.Font(c, 11))
		}
		if len(lines) > remaining {
			ui.Text(c, locales.Text("… (定义过长，仅展示前 500 行)")).FontSize(theme.Font(c, 11))
			return
		}
		remaining -= len(lines)
	}
}
