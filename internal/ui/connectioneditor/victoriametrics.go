package connectioneditor

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) advanceVictoriaMetricsOptions(p *connections.Profile) error {
	values := []*int{&p.VictoriaMetricsOptions.ConnectTimeoutSeconds, &p.VictoriaMetricsOptions.RequestTimeoutSeconds}
	labels := []string{"VictoriaMetrics 连接超时", "VictoriaMetrics 请求超时"}
	for i, target := range values {
		n, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[i]))
		limit := 120
		if i == 1 {
			limit = 600
		}
		if err != nil || n < 1 || n > limit {
			return fieldError(labels[i], "高级", "请检查 VictoriaMetrics 超时设置")
		}
		*target = n
	}
	return nil
}

func (s *State) setVictoriaMetricsAuth(auth string) {
	if s.connectionDraft.Kind != connections.VictoriaMetrics || auth == s.connectionDraft.VictoriaMetricsOptions.Auth || auth != "none" && auth != "basic" {
		return
	}
	s.cancelMySQLConnectionTest()
	s.connectionDraft.VictoriaMetricsOptions.Auth = auth
	s.victoriaMetricsAuthChoice = victoriaMetricsAuthCaption(auth)
	s.connectionDraft.Username = ""
	s.connectionSecret = ""
	s.connectionSavePassword = false
	s.connectionError, s.validationField, s.validationErrorField = "", "", ""
}

func victoriaMetricsAuthCaption(auth string) string {
	if auth == "basic" {
		return "用户名和密码"
	}
	return "无认证"
}

func (s *State) editorVictoriaMetricsFields(c *ui.Context, labelWidth, fieldWidth float32) {
	o := &s.connectionDraft.VictoriaMetricsOptions
	s.editorInputRow(c, "API 路径：", "VictoriaMetrics API 路径", &o.APIPath, labelWidth, fieldWidth)
	s.editorInputRow(c, "回看窗口：", "VictoriaMetrics 回看窗口", &o.Lookback, labelWidth, fieldWidth)
	theme.Field(c, locales.Text("认证方式："), func() {
		connectionFormSelect(c, &s.victoriaMetricsAuthChoice, []string{"无认证", "用户名和密码"}, "VictoriaMetrics 认证方式", fieldWidth, false)
	})
	if s.victoriaMetricsAuthChoice == "用户名和密码" {
		s.setVictoriaMetricsAuth("basic")
	} else {
		s.setVictoriaMetricsAuth("none")
	}
	if o.Auth == "basic" {
		s.editorInputRow(c, "用户名：", "用户名", &s.connectionDraft.Username, labelWidth, fieldWidth)
		theme.Field(c, locales.Text("密码："), func() { s.formTextInput(c, &s.connectionSecret, "VictoriaMetrics 密码", fieldWidth, false, true) })
		ui.Row(c).Height(theme.RowHeight(c, 28)).Gap(0).AlignItems(ui.Center).Children(func() { connectionFormCheckbox(c, &s.connectionSavePassword, "保存凭据", s.credentialVault == nil) })
	}
}

func (s *State) victoriaMetricsOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" && tab != "SSL" {
		return false
	}
	formWidth := connectionScaledFormWidth(c, width)
	labelWidth, fieldWidth := connectionFormLabelWidth, formWidth-connectionFormLabelWidth
	o := &s.connectionDraft.VictoriaMetricsOptions
	theme.Form(c, formWidth, func() {
		if tab == "高级" {
			s.editorInputRow(c, "连接超时（秒）", "VictoriaMetrics 连接超时", &s.engineNumbers[0], labelWidth, 120)
			s.editorInputRow(c, "请求超时（秒）", "VictoriaMetrics 请求超时", &s.engineNumbers[1], labelWidth, 120)
			return
		}
		ui.Text(c, locales.Text("VictoriaMetrics 默认端口 8428。require 模式仅加密，不验证服务器证书。"))
		theme.Field(c, locales.Text("TLS 模式："), func() {
			connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"verify-full", "require", "disable"}, "VictoriaMetrics TLS 模式", fieldWidth, false)
		})
		s.nativeTLSFile(c, "CA 证书", "VictoriaMetrics CA 证书", &o.CAFile, VictoriaMetricsCAFile, fieldWidth)
		s.editorInputRow(c, "证书服务器名", "证书服务器名", &o.ServerName, labelWidth, fieldWidth)
	})
	return true
}

func (s *State) validateVictoriaMetricsDraft(p connections.Profile) error {
	if !connections.ValidVictoriaMetricsLookback(p.VictoriaMetricsOptions.Lookback) {
		return fieldError("VictoriaMetrics 回看窗口", "常规", "请输入有效回看窗口，例如 1h 或 7d")
	}
	if _, err := connections.NormalizeVictoriaMetricsOptions(p.VictoriaMetricsOptions); err != nil {
		return fieldError("VictoriaMetrics API 路径", "常规", "请检查 VictoriaMetrics API 路径和认证设置")
	}
	cfg, err := connections.VictoriaMetricsProfileConfig(p)
	if err != nil {
		return fieldError("VictoriaMetrics TLS 模式", "SSL", "请检查 VictoriaMetrics 用户名和 TLS 设置")
	}
	if s.connectionSecret != "" && connections.ValidateVictoriaMetricsCredential(cfg, s.connectionSecret) != nil {
		return fieldError("VictoriaMetrics 密码", "常规", "请检查 VictoriaMetrics 密码")
	}
	return nil
}
