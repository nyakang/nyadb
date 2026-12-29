package connectioneditor

import (
	"github.com/egoist/mygo/ui"

	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) editorMQTTFields(c *ui.Context, labelWidth, fieldWidth float32) {
	p := &s.connectionDraft
	themeField := func(caption string, build func()) {
		s.formField(c, caption, caption, build)
	}
	themeField("传输协议：", func() {
		connectionFormSelect(c, &p.MQTTOptions.Transport, []string{"tcp", "websocket"}, "MQTT 传输协议", fieldWidth, false)
	})
	themeField("MQTT 版本：", func() {
		connectionFormSelect(c, &p.MQTTOptions.ProtocolVersion, []string{"v3", "v4", "v5"}, "MQTT 协议版本", fieldWidth, false)
	})
	if p.MQTTOptions.Transport == "websocket" {
		s.editorInputRow(c, "WebSocket 路径：", "WebSocket 路径", &p.MQTTOptions.WebSocketPath, labelWidth, fieldWidth)
	}
}

func (s *State) mqttOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "SSL" {
		return false
	}
	formWidth := connectionScaledFormWidth(c, width)
	labelWidth := connectionFormLabelWidth
	fieldWidth := formWidth - labelWidth
	o := &s.connectionDraft.MQTTOptions
	theme.Form(c, formWidth, func() {
		theme.Field(c, locales.Text("TLS 模式："), func() {
			connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"disable", "require", "verify-full"}, "MQTT TLS 模式", fieldWidth, false)
		})
		s.nativeTLSFile(c, "CA 证书文件：", "MQTT CA 证书文件", &o.CAFile, MQTTCAFile, fieldWidth)
		s.nativeTLSFile(c, "客户端证书文件：", "MQTT 客户端证书文件", &o.ClientCertFile, MQTTCertificateFile, fieldWidth)
		s.nativeTLSFile(c, "客户端密钥文件：", "MQTT 客户端密钥文件", &o.ClientKeyFile, MQTTKeyFile, fieldWidth)
		ui.Text(c, locales.Text("verify-full 使用 CA 文件校验证书；require 仅加密并跳过服务器证书校验。"))
	})
	return true
}
