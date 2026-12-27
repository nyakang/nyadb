package connectioneditor

import (
	"github.com/egoist/mygo/ui"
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
