package connectioneditor

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"strconv"
	"strings"
)

func (s *State) rocketMQOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" && tab != "SSL" {
		return false
	}
	formWidth := connectionScaledFormWidth(c, width)
	labelWidth := connectionFormLabelWidth
	fieldWidth := formWidth - labelWidth
	if tab == "SSL" {
		theme.Form(c, formWidth, func() {
			theme.Field(c, "TLS 模式：", func() {
				connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"disable", "require", "verify-full"}, "RocketMQ TLS 模式", fieldWidth, false)
			})
		})
		return true
	}
	o := &s.connectionDraft.RocketMQOptions
	theme.Form(c, formWidth, func() {
		s.editorInputRow(c, "消费者组：", "RocketMQ 消费者组", &o.GroupID, labelWidth, fieldWidth)
		s.editorInputRow(c, "默认 Topic：", "RocketMQ 默认 Topic", &o.Topic, labelWidth, fieldWidth)
		s.editorInputRow(c, "连接超时（秒）：", "RocketMQ 连接超时", &s.engineNumbers[0], labelWidth, 120)
	})
	return true
}
func (s *State) initializeRocketMQInputs() {
	s.engineNumbers[0] = strconv.Itoa(s.connectionDraft.RocketMQOptions.ConnectTimeoutSeconds)
}
func (s *State) advanceRocketMQOptions(p *connections.Profile) error {
	n, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[0]))
	if err != nil || n < 1 || n > 300 {
		return &FieldError{Field: "连接超时", Page: "高级", Message: fmt.Sprintf("连接超时：请输入 1–300 之间的整数")}
	}
	p.RocketMQOptions.ConnectTimeoutSeconds = n
	o, e := connections.NormalizeRocketMQOptions(p.RocketMQOptions)
	p.RocketMQOptions = o
	return e
}
