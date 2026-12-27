package connectioneditor

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) initializeHBaseInputs() {
	o := s.connectionDraft.HBaseOptions
	s.engineNumbers = [4]string{strconv.Itoa(o.ConnectTimeoutSeconds), strconv.Itoa(o.QueryTimeoutSeconds), "", ""}
}

func (s *State) advanceHBaseOptions(p *connections.Profile) error {
	o := &p.HBaseOptions
	for i, target := range []*int{&o.ConnectTimeoutSeconds, &o.QueryTimeoutSeconds} {
		n, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[i]))
		if err != nil {
			return fieldError("HBase 连接参数", "高级", "请输入有效范围内的整数")
		}
		*target = n
	}
	checked, err := connections.NormalizeHBaseOptions(*o)
	*o = checked
	return err
}

func (s *State) hbaseOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" {
		if tab == "SSL" {
			theme.Form(c, connectionScaledFormWidth(c, width), func() {
				ui.Text(c, locales.Text("HBase REST TLS 需要服务端提供 HTTPS 端口，证书校验选项将在后续版本开放。"))
			})
			return true
		}
		return false
	}
	theme.Form(c, connectionScaledFormWidth(c, width), func() {
		s.editorInputRow(c, "连接超时（秒）", "连接超时（秒）", &s.engineNumbers[0], connectionFormLabelWidth, 120)
		s.editorInputRow(c, "查询超时（秒）", "查询超时（秒）", &s.engineNumbers[1], connectionFormLabelWidth, 120)
		connectionFormCheckbox(c, &s.connectionDraft.HBaseOptions.ReadOnly, "只读模式", false)
	})
	return true
}
