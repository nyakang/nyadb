package connectioneditor

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

func (s *State) initializeManticoreInputs() {
	o := s.connectionDraft.ManticoreOptions
	s.engineNumbers = [4]string{strconv.Itoa(o.ConnectTimeoutSeconds), strconv.Itoa(o.QueryTimeoutSeconds), strconv.Itoa(o.MaxConnections), strconv.Itoa(o.SQLMaxConnections)}
}
func (s *State) advanceManticoreOptions(p *connections.Profile) error {
	o := &p.ManticoreOptions
	for i, target := range []*int{&o.ConnectTimeoutSeconds, &o.QueryTimeoutSeconds, &o.MaxConnections, &o.SQLMaxConnections} {
		n, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[i]))
		if err != nil {
			return fieldError("最大连接数", "高级", "请输入有效范围内的整数")
		}
		*target = n
	}
	checked, err := connections.NormalizeManticoreOptions(*o)
	*o = checked
	return err
}
func (s *State) manticoreOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" {
		return false
	}
	theme.Form(c, connectionScaledFormWidth(c, width), func() {
		for i, label := range []string{"连接超时（秒）", "查询超时（秒）", "后台连接上限", "SQL 会话上限"} {
			s.editorInputRow(c, label, label, &s.engineNumbers[i], connectionFormLabelWidth, 120)
		}
	})
	return true
}
