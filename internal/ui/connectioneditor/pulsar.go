package connectioneditor

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"strconv"
	"strings"
)

func (s *State) pulsarOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" && tab != "SSL" {
		return false
	}
	formWidth := connectionScaledFormWidth(c, width)
	labelWidth := connectionFormLabelWidth
	fieldWidth := formWidth - labelWidth
	if tab == "SSL" {
		theme.Form(c, formWidth, func() {
			theme.Field(c, "TLS 模式：", func() {
				connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"disable", "require", "verify-full"}, "Pulsar TLS 模式", fieldWidth, false)
			})
			o := &s.connectionDraft.PulsarOptions
			s.nativeTLSFile(c, "CA 证书文件", "Pulsar CA 证书文件", &o.CAFile, PulsarCAFile, fieldWidth)
			s.nativeTLSFile(c, "客户端证书文件", "Pulsar 客户端证书文件", &o.ClientCertFile, PulsarCertificateFile, fieldWidth)
			s.nativeTLSFile(c, "客户端私钥文件", "Pulsar 客户端私钥文件", &o.ClientKeyFile, PulsarKeyFile, fieldWidth)
			s.editorInputRow(c, "服务器名称", "Pulsar TLS 服务器名称", &o.ServerName, labelWidth, fieldWidth)
			connectionFormCheckbox(c, &o.InsecureSkipVerify, "跳过 TLS 证书校验", s.connectionDraft.TLSMode == "require")
			ui.Text(c, "verify-full 会校验证书链和服务器名称，客户端证书与私钥必须成对设置。")
		})
		return true
	}
	o := &s.connectionDraft.PulsarOptions
	theme.Form(c, formWidth, func() {
		s.editorInputRow(c, "租户：", "Pulsar 租户", &o.Tenant, labelWidth, fieldWidth)
		s.editorInputRow(c, "命名空间：", "Pulsar 命名空间", &o.Namespace, labelWidth, fieldWidth)
		s.editorInputRow(c, "订阅：", "Pulsar 订阅", &o.Subscription, labelWidth, fieldWidth)
		s.editorInputRow(c, "默认 Topic：", "Pulsar 默认 Topic", &o.Topic, labelWidth, fieldWidth)
		s.editorInputRow(c, "分区数：", "Pulsar Topic 分区数", &s.engineNumbers[2], labelWidth, 120)
		s.editorInputRow(c, "Admin 端口：", "Pulsar Admin 端口", &s.engineNumbers[1], labelWidth, 120)
		s.editorInputRow(c, "连接超时（秒）：", "Pulsar 连接超时", &s.engineNumbers[0], labelWidth, 120)
	})
	return true
}
func (s *State) initializePulsarInputs() {
	s.engineNumbers[0] = strconv.Itoa(s.connectionDraft.PulsarOptions.ConnectTimeoutSeconds)
	s.engineNumbers[1] = strconv.Itoa(int(s.connectionDraft.PulsarOptions.AdminPort))
	s.engineNumbers[2] = strconv.Itoa(s.connectionDraft.PulsarOptions.Partitions)
}
func (s *State) advancePulsarOptions(p *connections.Profile) error {
	n, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[0]))
	if err != nil || n < 1 || n > 300 {
		return &FieldError{Field: "连接超时", Page: "高级", Message: fmt.Sprintf("连接超时：请输入 1–300 之间的整数")}
	}
	ap, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[1]))
	if err != nil || ap < 1 || ap > 65535 {
		return &FieldError{Field: "Admin 端口", Page: "高级", Message: "Admin 端口：请输入 1–65535 之间的整数"}
	}
	partitions, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[2]))
	if err != nil || partitions < 1 || partitions > 1000 {
		return &FieldError{Field: "分区数", Page: "高级", Message: "分区数：请输入 1–1000 之间的整数"}
	}
	p.PulsarOptions.ConnectTimeoutSeconds = n
	p.PulsarOptions.AdminPort = uint16(ap)
	p.PulsarOptions.Partitions = partitions
	o, e := connections.NormalizePulsarOptions(p.PulsarOptions)
	p.PulsarOptions = o
	return e
}
