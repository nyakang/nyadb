package connectioneditor

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) advanceMilvusOptions(p *connections.Profile) error {
	values := []*int{&p.MilvusOptions.ConnectTimeoutSeconds, &p.MilvusOptions.RequestTimeoutSeconds}
	labels := []string{"Milvus 连接超时", "Milvus 请求超时"}
	for i, target := range values {
		n, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[i]))
		limit := 120
		if i == 1 {
			limit = 600
		}
		if err != nil || n < 1 || n > limit {
			return fieldError(labels[i], "高级", "请检查 Milvus 超时设置")
		}
		*target = n
	}
	return nil
}

func (s *State) setMilvusAuth(auth string) {
	if s.connectionDraft.Kind != connections.Milvus || auth == s.connectionDraft.MilvusOptions.Auth || auth != "none" && auth != "password" {
		return
	}
	s.cancelMySQLConnectionTest()
	s.connectionDraft.MilvusOptions.Auth = auth
	if auth == "none" {
		s.connectionDraft.Username = ""
	} else if strings.TrimSpace(s.connectionDraft.Username) == "" {
		s.connectionDraft.Username = "root"
	}
	s.milvusAuthChoice = milvusAuthCaption(auth)
	s.connectionSecret = ""
	s.connectionSavePassword = false
	s.connectionError, s.validationField, s.validationErrorField = "", "", ""
}

func milvusAuthCaption(auth string) string {
	if auth == "password" {
		return "用户名和密码"
	}
	return "无认证"
}

func (s *State) editorMilvusFields(c *ui.Context, labelWidth, fieldWidth float32) {
	o := &s.connectionDraft.MilvusOptions
	s.editorInputRow(c, "数据库：", "Milvus 数据库", &s.connectionDraft.Database, labelWidth, fieldWidth)
	theme.Field(c, locales.Text("认证方式："), func() {
		connectionFormSelect(c, &s.milvusAuthChoice, []string{"无认证", "用户名和密码"}, "Milvus 认证方式", fieldWidth, false)
	})
	if s.milvusAuthChoice == "用户名和密码" {
		s.setMilvusAuth("password")
	} else {
		s.setMilvusAuth("none")
	}
	if o.Auth == "password" {
		s.editorInputRow(c, "用户名：", "Milvus 用户名", &s.connectionDraft.Username, labelWidth, fieldWidth)
		theme.Field(c, locales.Text("密码："), func() { s.formTextInput(c, &s.connectionSecret, "Milvus 密码", fieldWidth, false, true) })
		ui.Row(c).Height(theme.RowHeight(c, 28)).Gap(0).AlignItems(ui.Center).Children(func() { connectionFormCheckbox(c, &s.connectionSavePassword, "保存凭据", s.credentialVault == nil) })
	}
}

func (s *State) milvusOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" && tab != "SSL" {
		return false
	}
	formWidth := connectionScaledFormWidth(c, width)
	labelWidth, fieldWidth := connectionFormLabelWidth, formWidth-connectionFormLabelWidth
	o := &s.connectionDraft.MilvusOptions
	theme.Form(c, formWidth, func() {
		if tab == "高级" {
			s.editorInputRow(c, "连接超时（秒）", "Milvus 连接超时", &s.engineNumbers[0], labelWidth, 120)
			s.editorInputRow(c, "请求超时（秒）", "Milvus 请求超时", &s.engineNumbers[1], labelWidth, 120)
			return
		}
		ui.Text(c, locales.Text("Milvus REST 默认端口 19530。require 模式仅加密，不验证服务器证书。"))
		theme.Field(c, locales.Text("TLS 模式："), func() {
			connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"verify-full", "require", "disable"}, "Milvus TLS 模式", fieldWidth, false)
		})
		s.nativeTLSFile(c, "CA 证书", "Milvus CA 证书", &o.CAFile, MilvusCAFile, fieldWidth)
		s.editorInputRow(c, "证书服务器名", "证书服务器名", &o.ServerName, labelWidth, fieldWidth)
		s.nativeTLSFile(c, "客户端证书", "Milvus 客户端证书", &o.ClientCertFile, MilvusCertificateFile, fieldWidth)
		s.nativeTLSFile(c, "客户端私钥", "Milvus 客户端私钥", &o.ClientKeyFile, MilvusKeyFile, fieldWidth)
	})
	return true
}

func (s *State) validateMilvusDraft(p connections.Profile) error {
	if _, err := connections.NormalizeMilvusOptions(p.MilvusOptions); err != nil {
		return fieldError("Milvus 认证方式", "常规", "请检查 Milvus 认证设置")
	}
	if p.MilvusOptions.Auth == "password" && strings.TrimSpace(p.Username) == "" {
		return fieldError("Milvus 用户名", "常规", "请输入 Milvus 用户名")
	}
	cfg, err := connections.MilvusProfileConfig(p)
	if err != nil {
		return fieldError("Milvus TLS 模式", "SSL", "请检查 Milvus TLS 和客户端证书设置")
	}
	if s.connectionSecret != "" && connections.ValidateMilvusCredential(cfg, s.connectionSecret) != nil {
		return fieldError("Milvus 密码", "常规", "请检查 Milvus 密码")
	}
	return nil
}
