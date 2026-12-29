package connectioneditor

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"strconv"
	"strings"
)

func (s *State) rabbitMQOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" && tab != "SSL" {
		return false
	}
	formWidth := connectionScaledFormWidth(c, width)
	labelWidth := connectionFormLabelWidth
	fieldWidth := formWidth - labelWidth
	if tab == "SSL" {
		theme.Form(c, formWidth, func() {
			theme.Field(c, "TLS 模式：", func() {
				connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"disable", "require", "verify-full"}, "RabbitMQ TLS 模式", fieldWidth, false)
			})
			o := &s.connectionDraft.RabbitMQOptions
			s.nativeTLSFile(c, "CA 证书文件", "RabbitMQ CA 证书文件", &o.CAFile, RabbitMQCAFile, fieldWidth)
			s.nativeTLSFile(c, "客户端证书文件", "RabbitMQ 客户端证书文件", &o.ClientCertFile, RabbitMQCertificateFile, fieldWidth)
			s.nativeTLSFile(c, "客户端私钥文件", "RabbitMQ 客户端私钥文件", &o.ClientKeyFile, RabbitMQKeyFile, fieldWidth)
			s.editorInputRow(c, "服务器名称", "RabbitMQ TLS 服务器名称", &o.ServerName, labelWidth, fieldWidth)
			connectionFormCheckbox(c, &o.InsecureSkipVerify, "跳过 TLS 证书校验", s.connectionDraft.TLSMode == "require")
			ui.Text(c, "verify-full 会校验证书链和服务器名称，客户端证书与私钥必须成对设置。")
		})
		return true
	}
	o := &s.connectionDraft.RabbitMQOptions
	theme.Form(c, formWidth, func() {
		s.editorInputRow(c, "虚拟主机：", "RabbitMQ 虚拟主机", &o.VHost, labelWidth, fieldWidth)
		s.editorInputRow(c, "管理端口：", "RabbitMQ 管理端口", &s.engineNumbers[0], labelWidth, 120)
		s.editorInputRow(c, "默认队列：", "RabbitMQ 默认队列", &o.Queue, labelWidth, fieldWidth)
		s.editorInputRow(c, "默认路由键：", "RabbitMQ 默认路由键", &o.RoutingKey, labelWidth, fieldWidth)
	})
	return true
}

func (s *State) initializeRabbitMQInputs() {
	s.engineNumbers[0] = strconv.Itoa(int(s.connectionDraft.RabbitMQOptions.ManagementPort))
}

func (s *State) advanceRabbitMQOptions(p *connections.Profile) error {
	n, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[0]))
	if err != nil || n < 1 || n > 65535 {
		return &FieldError{Field: "管理端口", Page: "高级", Message: fmt.Sprintf("%s：请输入有效端口", "管理端口")}
	}
	p.RabbitMQOptions.ManagementPort = uint16(n)
	o, err := connections.NormalizeRabbitMQOptions(p.RabbitMQOptions)
	p.RabbitMQOptions = o
	return err
}
