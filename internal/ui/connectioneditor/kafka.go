package connectioneditor

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

func (s *State) kafkaOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" && tab != "SSL" {
		return false
	}
	formWidth := connectionScaledFormWidth(c, width)
	labelWidth := connectionFormLabelWidth
	fieldWidth := formWidth - labelWidth
	if tab == "SSL" {
		theme.Form(c, formWidth, func() {
			theme.Field(c, "TLS 模式：", func() {
				connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"disable", "require", "verify-full"}, "Kafka TLS 模式", fieldWidth, false)
			})
			o := &s.connectionDraft.KafkaOptions
			s.nativeTLSFile(c, "CA 证书文件", "Kafka CA 证书文件", &o.CAFile, KafkaCAFile, fieldWidth)
			s.nativeTLSFile(c, "客户端证书文件", "Kafka 客户端证书文件", &o.ClientCertFile, KafkaCertificateFile, fieldWidth)
			s.nativeTLSFile(c, "客户端私钥文件", "Kafka 客户端私钥文件", &o.ClientKeyFile, KafkaKeyFile, fieldWidth)
			s.editorInputRow(c, "服务器名称", "Kafka TLS 服务器名称", &o.ServerName, labelWidth, fieldWidth)
			connectionFormCheckbox(c, &o.InsecureSkipVerify, "跳过 TLS 证书校验", s.connectionDraft.TLSMode == "require")
			ui.Text(c, "verify-full 会校验证书链和服务器名称，客户端证书与私钥必须成对设置。")
		})
		return true
	}
	o := &s.connectionDraft.KafkaOptions
	theme.Form(c, formWidth, func() {
		s.editorInputRow(c, "消费者组：", "Kafka 消费者组", &o.GroupID, labelWidth, fieldWidth)
		s.editorInputRow(c, "默认 Topic：", "Kafka 默认 Topic", &o.Topic, labelWidth, fieldWidth)
		s.editorInputRow(c, "连接超时（秒）：", "Kafka 连接超时", &s.engineNumbers[0], labelWidth, 120)
		connectionFormSelect(c, &o.SASLMechanism, []string{"none", "plain", "scram-sha-256", "scram-sha-512"}, "Kafka SASL 机制", fieldWidth, false)
	})
	return true
}
func (s *State) initializeKafkaInputs() {
	s.engineNumbers[0] = strconv.Itoa(s.connectionDraft.KafkaOptions.ConnectTimeoutSeconds)
}
func (s *State) advanceKafkaOptions(p *connections.Profile) error {
	n, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[0]))
	if err != nil || n < 1 || n > 300 {
		return &FieldError{Field: "连接超时", Page: "高级", Message: fmt.Sprintf("%s：请输入 1–300 之间的整数", "连接超时")}
	}
	p.KafkaOptions.ConnectTimeoutSeconds = n
	o, err := connections.NormalizeKafkaOptions(p.KafkaOptions)
	p.KafkaOptions = o
	return err
}
