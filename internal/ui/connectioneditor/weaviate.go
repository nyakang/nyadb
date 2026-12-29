package connectioneditor

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) advanceWeaviateOptions(p *connections.Profile) error {
	values := []*int{&p.WeaviateOptions.ConnectTimeoutSeconds, &p.WeaviateOptions.RequestTimeoutSeconds}
	labels := []string{"Weaviate 连接超时", "Weaviate 请求超时"}
	for i, target := range values {
		n, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[i]))
		limit := 120
		if i == 1 {
			limit = 600
		}
		if err != nil || n < 1 || n > limit {
			return fieldError(labels[i], "高级", "请检查 Weaviate 超时设置")
		}
		*target = n
	}
	return nil
}

func (s *State) setWeaviateAuth(auth string) {
	if s.connectionDraft.Kind != connections.Weaviate || auth == s.connectionDraft.WeaviateOptions.Auth || auth != "none" && auth != "token" {
		return
	}
	s.cancelMySQLConnectionTest()
	s.connectionDraft.WeaviateOptions.Auth = auth
	s.weaviateAuthChoice = weaviateAuthCaption(auth)
	s.connectionSecret = ""
	s.connectionSavePassword = false
	s.connectionError, s.validationField, s.validationErrorField = "", "", ""
}

func weaviateAuthCaption(auth string) string {
	if auth == "token" {
		return "Token"
	}
	return "无认证"
}

func (s *State) editorWeaviateFields(c *ui.Context, labelWidth, fieldWidth float32) {
	o := &s.connectionDraft.WeaviateOptions
	theme.Field(c, locales.Text("认证方式："), func() {
		connectionFormSelect(c, &s.weaviateAuthChoice, []string{"无认证", "Token"}, "Weaviate 认证方式", fieldWidth, false)
	})
	if s.weaviateAuthChoice == "Token" {
		s.setWeaviateAuth("token")
	} else {
		s.setWeaviateAuth("none")
	}
	if o.Auth == "token" {
		theme.Field(c, locales.Text("Token："), func() { s.formTextInput(c, &s.connectionSecret, "Weaviate Token", fieldWidth, false, true) })
		ui.Row(c).Height(theme.RowHeight(c, 28)).Gap(0).AlignItems(ui.Center).Children(func() { connectionFormCheckbox(c, &s.connectionSavePassword, "保存凭据", s.credentialVault == nil) })
	}
}

func (s *State) weaviateOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" && tab != "SSL" {
		return false
	}
	formWidth := connectionScaledFormWidth(c, width)
	labelWidth, fieldWidth := connectionFormLabelWidth, formWidth-connectionFormLabelWidth
	o := &s.connectionDraft.WeaviateOptions
	theme.Form(c, formWidth, func() {
		if tab == "高级" {
			s.editorInputRow(c, "连接超时（秒）", "Weaviate 连接超时", &s.engineNumbers[0], labelWidth, 120)
			s.editorInputRow(c, "请求超时（秒）", "Weaviate 请求超时", &s.engineNumbers[1], labelWidth, 120)
			return
		}
		ui.Text(c, locales.Text("Weaviate REST 默认端口 8080。require 模式仅加密，不验证服务器证书。"))
		theme.Field(c, locales.Text("TLS 模式："), func() {
			connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"verify-full", "require", "disable"}, "Weaviate TLS 模式", fieldWidth, false)
		})
		s.nativeTLSFile(c, "CA 证书", "Weaviate CA 证书", &o.CAFile, WeaviateCAFile, fieldWidth)
		s.editorInputRow(c, "证书服务器名", "证书服务器名", &o.ServerName, labelWidth, fieldWidth)
		s.nativeTLSFile(c, "客户端证书", "Weaviate 客户端证书", &o.ClientCertFile, WeaviateCertificateFile, fieldWidth)
		s.nativeTLSFile(c, "客户端私钥", "Weaviate 客户端私钥", &o.ClientKeyFile, WeaviateKeyFile, fieldWidth)
	})
	return true
}

func (s *State) validateWeaviateDraft(p connections.Profile) error {
	if _, err := connections.NormalizeWeaviateOptions(p.WeaviateOptions); err != nil {
		return fieldError("Weaviate 认证方式", "常规", "请检查 Weaviate 认证设置")
	}
	cfg, err := connections.WeaviateProfileConfig(p)
	if err != nil {
		return fieldError("Weaviate TLS 模式", "SSL", "请检查 Weaviate TLS 和客户端证书设置")
	}
	if s.connectionSecret != "" && connections.ValidateWeaviateCredential(cfg, s.connectionSecret) != nil {
		return fieldError("Weaviate Token", "常规", "请检查 Weaviate Token")
	}
	return nil
}
