package connectioneditor

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) advanceInfluxDB3Options(p *connections.Profile) error {
	values := []*int{&p.InfluxDB3Options.ConnectTimeoutSeconds, &p.InfluxDB3Options.RequestTimeoutSeconds}
	labels := []string{"InfluxDB3 连接超时", "InfluxDB3 请求超时"}
	for i, target := range values {
		n, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[i]))
		limit := 120
		if i == 1 {
			limit = 600
		}
		if err != nil || n < 1 || n > limit {
			return fieldError(labels[i], "高级", "请检查 InfluxDB3 超时设置")
		}
		*target = n
	}
	return nil
}

func (s *State) setInfluxDB3Auth(auth string) {
	if s.connectionDraft.Kind != connections.InfluxDB3 || auth == s.connectionDraft.InfluxDB3Options.Auth || auth != "none" && auth != "token" {
		return
	}
	s.cancelMySQLConnectionTest()
	s.connectionDraft.InfluxDB3Options.Auth = auth
	s.influxDB3AuthChoice = influxDB3AuthCaption(auth)
	s.connectionSecret = ""
	s.connectionSavePassword = false
	s.connectionError, s.validationField, s.validationErrorField = "", "", ""
}

func influxDB3AuthCaption(auth string) string {
	if auth == "token" {
		return "Token"
	}
	return "无认证"
}

func (s *State) editorInfluxDB3Fields(c *ui.Context, labelWidth, fieldWidth float32) {
	o := &s.connectionDraft.InfluxDB3Options
	s.editorInputRow(c, "初始数据库：", "初始数据库", &s.connectionDraft.Database, labelWidth, fieldWidth)
	theme.Field(c, locales.Text("认证方式："), func() {
		connectionFormSelect(c, &s.influxDB3AuthChoice, []string{"无认证", "Token"}, "InfluxDB3 认证方式", fieldWidth, false)
	})
	if s.influxDB3AuthChoice == "Token" {
		s.setInfluxDB3Auth("token")
	} else {
		s.setInfluxDB3Auth("none")
	}
	if o.Auth == "token" {
		theme.Field(c, locales.Text("Token："), func() { s.formTextInput(c, &s.connectionSecret, "InfluxDB3 Token", fieldWidth, false, true) })
		ui.Row(c).Height(theme.RowHeight(c, 28)).Gap(0).AlignItems(ui.Center).Children(func() { connectionFormCheckbox(c, &s.connectionSavePassword, "保存凭据", s.credentialVault == nil) })
	}
}

func (s *State) influxDB3Options(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" && tab != "SSL" {
		return false
	}
	formWidth := connectionScaledFormWidth(c, width)
	labelWidth, fieldWidth := connectionFormLabelWidth, formWidth-connectionFormLabelWidth
	o := &s.connectionDraft.InfluxDB3Options
	theme.Form(c, formWidth, func() {
		if tab == "高级" {
			s.editorInputRow(c, "API 路径：", "InfluxDB3 API 路径", &o.APIPath, labelWidth, fieldWidth)
			s.editorInputRow(c, "URL 参数", "InfluxDB3 URL 参数", &o.URLParams, labelWidth, fieldWidth)
			s.editorInputRow(c, "连接超时（秒）", "InfluxDB3 连接超时", &s.engineNumbers[0], labelWidth, 120)
			s.editorInputRow(c, "请求超时（秒）", "InfluxDB3 请求超时", &s.engineNumbers[1], labelWidth, 120)
			return
		}
		ui.Text(c, locales.Text("InfluxDB3 REST 默认端口 8181。require 模式仅加密，不验证服务器证书。"))
		theme.Field(c, locales.Text("TLS 模式："), func() {
			connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"verify-full", "require", "disable"}, "InfluxDB3 TLS 模式", fieldWidth, false)
		})
		s.nativeTLSFile(c, "CA 证书", "InfluxDB3 CA 证书", &o.CAFile, InfluxDB3CAFile, fieldWidth)
		s.editorInputRow(c, "证书服务器名", "证书服务器名", &o.ServerName, labelWidth, fieldWidth)
	})
	return true
}

func (s *State) validateInfluxDB3Draft(p connections.Profile) error {
	if _, err := connections.NormalizeInfluxDB3Options(p.InfluxDB3Options); err != nil {
		return fieldError("InfluxDB3 认证方式", "常规", "请检查 InfluxDB3 认证设置")
	}
	cfg, err := connections.InfluxDB3ProfileConfig(p)
	if err != nil {
		return fieldError("InfluxDB3 TLS 模式", "SSL", "请检查 InfluxDB3 连接和 TLS 设置")
	}
	if s.connectionSecret != "" && connections.ValidateInfluxDB3Credential(cfg, s.connectionSecret) != nil {
		return fieldError("InfluxDB3 Token", "常规", "请检查 InfluxDB3 Token")
	}
	return nil
}
