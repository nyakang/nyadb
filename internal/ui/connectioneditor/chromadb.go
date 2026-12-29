package connectioneditor

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) advanceChromaOptions(p *connections.Profile) error {
	values := []*int{&p.ChromaOptions.ConnectTimeoutSeconds, &p.ChromaOptions.RequestTimeoutSeconds}
	labels := []string{"ChromaDB 连接超时", "ChromaDB 请求超时"}
	for i, target := range values {
		n, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[i]))
		limit := 120
		if i == 1 {
			limit = 600
		}
		if err != nil || n < 1 || n > limit {
			return fieldError(labels[i], "高级", "请检查 ChromaDB 超时设置")
		}
		*target = n
	}
	return nil
}

func (s *State) setChromaAuth(auth string) {
	if s.connectionDraft.Kind != connections.ChromaDB || auth == s.connectionDraft.ChromaOptions.Auth || auth != "none" && auth != "token" {
		return
	}
	s.cancelMySQLConnectionTest()
	s.connectionDraft.ChromaOptions.Auth = auth
	s.chromaAuthChoice = chromaAuthCaption(auth)
	s.connectionSecret = ""
	s.connectionSavePassword = false
	s.connectionError, s.validationField, s.validationErrorField = "", "", ""
}

func chromaAuthCaption(auth string) string {
	if auth == "token" {
		return "Token"
	}
	return "无认证"
}

func (s *State) editorChromaFields(c *ui.Context, labelWidth, fieldWidth float32) {
	o := &s.connectionDraft.ChromaOptions
	s.editorInputRow(c, "租户：", "ChromaDB 租户", &s.connectionDraft.Username, labelWidth, fieldWidth)
	s.editorInputRow(c, "数据库：", "ChromaDB 数据库", &s.connectionDraft.Database, labelWidth, fieldWidth)
	theme.Field(c, locales.Text("认证方式："), func() {
		connectionFormSelect(c, &s.chromaAuthChoice, []string{"无认证", "Token"}, "ChromaDB 认证方式", fieldWidth, false)
	})
	if s.chromaAuthChoice == "Token" {
		s.setChromaAuth("token")
	} else {
		s.setChromaAuth("none")
	}
	if o.Auth == "token" {
		theme.Field(c, locales.Text("Token："), func() { s.formTextInput(c, &s.connectionSecret, "ChromaDB Token", fieldWidth, false, true) })
		ui.Row(c).Height(theme.RowHeight(c, 28)).Gap(0).AlignItems(ui.Center).Children(func() { connectionFormCheckbox(c, &s.connectionSavePassword, "保存凭据", s.credentialVault == nil) })
	}
}

func (s *State) chromaOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" && tab != "SSL" {
		return false
	}
	formWidth := connectionScaledFormWidth(c, width)
	labelWidth, fieldWidth := connectionFormLabelWidth, formWidth-connectionFormLabelWidth
	o := &s.connectionDraft.ChromaOptions
	theme.Form(c, formWidth, func() {
		if tab == "高级" {
			s.editorInputRow(c, "连接超时（秒）", "ChromaDB 连接超时", &s.engineNumbers[0], labelWidth, 120)
			s.editorInputRow(c, "请求超时（秒）", "ChromaDB 请求超时", &s.engineNumbers[1], labelWidth, 120)
			return
		}
		ui.Text(c, locales.Text("ChromaDB API v2 默认端口 8000。require 模式仅加密，不验证服务器证书。"))
		theme.Field(c, locales.Text("TLS 模式："), func() {
			connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"verify-full", "require", "disable"}, "ChromaDB TLS 模式", fieldWidth, false)
		})
		s.nativeTLSFile(c, "CA 证书", "ChromaDB CA 证书", &o.CAFile, ChromaCAFile, fieldWidth)
		s.editorInputRow(c, "证书服务器名", "证书服务器名", &o.ServerName, labelWidth, fieldWidth)
		s.nativeTLSFile(c, "客户端证书", "ChromaDB 客户端证书", &o.ClientCertFile, ChromaCertificateFile, fieldWidth)
		s.nativeTLSFile(c, "客户端私钥", "ChromaDB 客户端私钥", &o.ClientKeyFile, ChromaKeyFile, fieldWidth)
	})
	return true
}

func (s *State) validateChromaDraft(p connections.Profile) error {
	if _, err := connections.NormalizeChromaOptions(p.ChromaOptions); err != nil {
		return fieldError("ChromaDB 认证方式", "常规", "请检查 ChromaDB 认证设置")
	}
	cfg, err := connections.ChromaProfileConfig(p)
	if err != nil {
		return fieldError("ChromaDB TLS 模式", "SSL", "请检查 ChromaDB TLS 和客户端证书设置")
	}
	if s.connectionSecret != "" && connections.ValidateChromaCredential(cfg, s.connectionSecret) != nil {
		return fieldError("ChromaDB Token", "常规", "请检查 ChromaDB Token")
	}
	return nil
}
