package connectioneditor

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) advanceInfluxDBOptions(p *connections.Profile) error {
	values := []*int{&p.InfluxDBOptions.ConnectTimeoutSeconds, &p.InfluxDBOptions.RequestTimeoutSeconds}
	labels := []string{"InfluxDB 连接超时", "InfluxDB 请求超时"}
	for i, target := range values {
		n, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[i]))
		limit := 120
		if i == 1 {
			limit = 600
		}
		if err != nil || n < 1 || n > limit {
			return fieldError(labels[i], "高级", "请检查 InfluxDB 超时设置")
		}
		*target = n
	}
	return nil
}

func (s *State) initializeInfluxDBInputs() {
	o := s.connectionDraft.InfluxDBOptions
	s.influxDBVersionChoice = strconv.Itoa(o.ServerVersion) + ".x"
	s.influxDBLanguageChoice = influxDBLanguageCaption(o.Language)
	s.influxDBAuthChoice = influxDBAuthCaption(o.Auth)
}

func (s *State) influxDBModeChanged(clearCredential bool) {
	s.cancelMySQLConnectionTest()
	s.engineFileVersion++
	if clearCredential {
		s.connectionSecret = ""
		s.connectionSavePassword = false
	}
	s.connectionError, s.validationField, s.validationErrorField = "", "", ""
	s.initializeInfluxDBInputs()
}

func (s *State) setInfluxDBVersion(version int) {
	if s.connectionDraft.Kind != connections.InfluxDB || version != 1 && version != 2 || version == s.connectionDraft.InfluxDBOptions.ServerVersion {
		return
	}
	o := &s.connectionDraft.InfluxDBOptions
	o.ServerVersion, o.Organization = version, ""
	o.Language, o.Auth = "influxql", "none"
	if version == 2 {
		o.Language, o.Auth = "flux", "token"
	}
	s.connectionDraft.Username, s.connectionDraft.Database = "", ""
	s.influxDBModeChanged(true)
}

func (s *State) setInfluxDBLanguage(language string) {
	o := &s.connectionDraft.InfluxDBOptions
	if s.connectionDraft.Kind != connections.InfluxDB || language == o.Language || language != "influxql" && language != "flux" || o.ServerVersion != 2 {
		return
	}
	o.Language = language
	// A Flux bucket is not an implied InfluxQL DBRP mapping. Let the user
	// explicitly select a target, including a native virtual mapping if desired.
	s.connectionDraft.Database = ""
	s.influxDBModeChanged(false)
}

func (s *State) setInfluxDBAuth(auth string) {
	o := &s.connectionDraft.InfluxDBOptions
	if s.connectionDraft.Kind != connections.InfluxDB || auth == o.Auth || o.ServerVersion != 1 || auth != "none" && auth != "basic" {
		return
	}
	o.Auth = auth
	s.connectionDraft.Username = ""
	s.influxDBModeChanged(true)
}

func influxDBAuthCaption(auth string) string {
	switch auth {
	case "token":
		return "Token"
	case "basic":
		return "用户名和密码"
	}
	return "无认证"
}
func influxDBLanguageCaption(language string) string {
	if language == "flux" {
		return "Flux"
	}
	return "InfluxQL"
}

func (s *State) editorInfluxDBFields(c *ui.Context, labelWidth, fieldWidth float32) {
	o := &s.connectionDraft.InfluxDBOptions
	theme.Field(c, locales.Text("服务器版本："), func() {
		connectionFormSelect(c, &s.influxDBVersionChoice, []string{"1.x", "2.x"}, "InfluxDB 服务器版本", fieldWidth, false)
	})
	if s.influxDBVersionChoice == "2.x" {
		s.setInfluxDBVersion(2)
	} else {
		s.setInfluxDBVersion(1)
	}
	theme.Field(c, locales.Text("查询语言："), func() {
		connectionFormSelect(c, &s.influxDBLanguageChoice, []string{"InfluxQL", "Flux"}, "InfluxDB 查询语言", fieldWidth, o.ServerVersion == 1)
	})
	if s.influxDBLanguageChoice == "Flux" {
		s.setInfluxDBLanguage("flux")
	} else {
		s.setInfluxDBLanguage("influxql")
	}
	if o.ServerVersion == 2 {
		s.editorInputRow(c, "组织：", "InfluxDB 组织", &o.Organization, labelWidth, fieldWidth)
	}
	caption, label := "初始数据库：", "初始数据库"
	if o.Language == "flux" {
		caption, label = "初始 bucket：", "InfluxDB bucket"
	} else if o.ServerVersion == 2 {
		caption, label = "DBRP 数据库：", "InfluxDB DBRP 数据库"
	}
	s.editorInputRow(c, caption, label, &s.connectionDraft.Database, labelWidth, fieldWidth)
	choices := []string{"无认证", "用户名和密码"}
	if o.ServerVersion == 2 {
		choices = []string{"Token"}
	}
	theme.Field(c, locales.Text("认证方式："), func() {
		connectionFormSelect(c, &s.influxDBAuthChoice, choices, "InfluxDB 认证方式", fieldWidth, o.ServerVersion == 2)
	})
	if o.ServerVersion == 1 {
		if s.influxDBAuthChoice == "用户名和密码" {
			s.setInfluxDBAuth("basic")
		} else {
			s.setInfluxDBAuth("none")
		}
	}
	if o.Auth == "basic" {
		s.editorInputRow(c, "用户名：", "用户名", &s.connectionDraft.Username, labelWidth, fieldWidth)
	}
	if o.Auth != "none" {
		caption, label := "密码：", "InfluxDB 密码"
		if o.Auth == "token" {
			caption, label = "Token：", "InfluxDB Token"
		}
		theme.Field(c, locales.Text(caption), func() { s.formTextInput(c, &s.connectionSecret, label, fieldWidth, false, true) })
		ui.Row(c).Height(theme.RowHeight(c, 28)).Gap(0).AlignItems(ui.Center).Children(func() { connectionFormCheckbox(c, &s.connectionSavePassword, "保存凭据", s.credentialVault == nil) })
	}
	ui.Text(c, locales.Text("切换版本或查询语言后，请重新选择数据库或 bucket。"))
}

func (s *State) influxDBOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" && tab != "SSL" {
		return false
	}
	formWidth := connectionScaledFormWidth(c, width)
	labelWidth, fieldWidth := connectionFormLabelWidth, formWidth-connectionFormLabelWidth
	o := &s.connectionDraft.InfluxDBOptions
	theme.Form(c, formWidth, func() {
		if tab == "高级" {
			s.editorInputRow(c, "API 路径：", "InfluxDB API 路径", &o.APIPath, labelWidth, fieldWidth)
			s.editorInputRow(c, "URL 参数", "InfluxDB URL 参数", &o.URLParams, labelWidth, fieldWidth)
			s.editorInputRow(c, "连接超时（秒）", "InfluxDB 连接超时", &s.engineNumbers[0], labelWidth, 120)
			s.editorInputRow(c, "请求超时（秒）", "InfluxDB 请求超时", &s.engineNumbers[1], labelWidth, 120)
			return
		}
		ui.Text(c, locales.Text("InfluxDB REST 默认端口 8086。require 模式仅加密，不验证服务器证书。"))
		theme.Field(c, locales.Text("TLS 模式："), func() {
			before := s.connectionDraft.TLSMode
			connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"verify-full", "require", "disable"}, "InfluxDB TLS 模式", fieldWidth, false)
			if before != s.connectionDraft.TLSMode {
				s.cancelMySQLConnectionTest()
				s.engineFileVersion++
			}
		})
		s.nativeTLSFile(c, "CA 证书", "InfluxDB CA 证书", &o.CAFile, InfluxDBCAFile, fieldWidth)
		s.editorInputRow(c, "证书服务器名", "证书服务器名", &o.ServerName, labelWidth, fieldWidth)
	})
	return true
}

func (s *State) validateInfluxDBDraft(p connections.Profile) error {
	o := p.InfluxDBOptions
	if o.ServerVersion != 1 && o.ServerVersion != 2 {
		return fieldError("InfluxDB 服务器版本", "常规", "请选择 InfluxDB 服务器版本")
	}
	if o.Language != "influxql" && o.Language != "flux" || o.ServerVersion == 1 && o.Language != "influxql" {
		return fieldError("InfluxDB 查询语言", "常规", "请选择兼容的 InfluxDB 查询语言")
	}
	if o.ServerVersion == 2 && strings.TrimSpace(o.Organization) == "" {
		return fieldError("InfluxDB 组织", "常规", "请输入 InfluxDB 组织")
	}
	if o.Auth == "basic" && p.Username == "" {
		return fieldError("用户名", "常规", "请输入用户名")
	}
	if _, err := connections.NormalizeInfluxDBOptions(o); err != nil {
		return fieldError("InfluxDB 认证方式", "常规", "请检查 InfluxDB 认证和连接选项")
	}
	cfg, err := connections.InfluxDBProfileConfig(p)
	if err != nil {
		return fieldError("InfluxDB TLS 模式", "SSL", "请检查 InfluxDB 连接和 TLS 设置")
	}
	if s.connectionSecret != "" && connections.ValidateInfluxDBCredential(cfg, s.connectionSecret) != nil {
		return fieldError("InfluxDB Token", "常规", "请检查 InfluxDB 凭据")
	}
	return nil
}
