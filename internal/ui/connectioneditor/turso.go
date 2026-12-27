package connectioneditor

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func initializeTursoInputs(o connections.TursoOptions) [4]string {
	return [4]string{strconv.Itoa(o.ConnectTimeoutSeconds), strconv.Itoa(o.QueryTimeoutSeconds), o.APIPath, ""}
}
func (s *State) advanceTursoOptions(p *connections.Profile) error {
	o := &p.TursoOptions
	for i, target := range []*int{&o.ConnectTimeoutSeconds, &o.QueryTimeoutSeconds} {
		n, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[i]))
		if err != nil {
			return fieldError("Turso 连接参数", "高级", "请输入有效范围内的整数")
		}
		*target = n
	}
	o.APIPath = strings.TrimSpace(s.engineNumbers[2])
	checked, err := connections.NormalizeTursoOptions(*o)
	*o = checked
	return err
}
func (s *State) tursoOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" {
		if tab == "SSL" {
			theme.Form(c, connectionScaledFormWidth(c, width), func() {
				ui.Text(c, locales.Text("Turso 使用 libSQL HTTP pipeline，TLS 验证选项由服务端 URL 控制。"))
			})
			return true
		}
		return false
	}
	theme.Form(c, connectionScaledFormWidth(c, width), func() {
		s.editorInputRow(c, "连接超时（秒）", "连接超时（秒）", &s.engineNumbers[0], connectionFormLabelWidth, 120)
		s.editorInputRow(c, "查询超时（秒）", "查询超时（秒）", &s.engineNumbers[1], connectionFormLabelWidth, 120)
		s.editorInputRow(c, "API 路径", "API 路径", &s.engineNumbers[2], connectionFormLabelWidth, 260)
		connectionFormCheckbox(c, &s.connectionDraft.TursoOptions.ReadOnly, "只读模式", false)
	})
	return true
}
