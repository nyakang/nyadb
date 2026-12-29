package connectioneditor

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

// editorDynamoDBFields mirrors DBX's endpoint, region and AWS principal form.
// Secret access keys and session tokens stay in the transient editor state.
func (s *State) editorDynamoDBFields(c *ui.Context, labelWidth, fieldWidth float32) {
	p := &s.connectionDraft
	s.editorInputRow(c, "Endpoint：", "DynamoDB 端点", &p.Host, labelWidth, fieldWidth)
	s.editorInputRow(c, "端口：", "DynamoDB 端口", &s.connectionPort, labelWidth, min(fieldWidth, float32(90)))
	theme.Field(c, locales.Text("TLS 模式："), func() {
		connectionFormSelect(c, &p.TLSMode, []string{"verify-full", "disable"}, "DynamoDB TLS 模式", fieldWidth, false)
	})
	s.editorInputRow(c, "区域：", "DynamoDB 区域", &p.Database, labelWidth, fieldWidth)
	s.editorInputRow(c, "访问密钥 ID：", "DynamoDB 访问密钥", &p.Username, labelWidth, fieldWidth)
	theme.Field(c, locales.Text("Secret Access Key："), func() {
		s.formTextInput(c, &s.connectionSecret, "DynamoDB Secret Access Key", fieldWidth, false, true)
	})
	theme.Field(c, locales.Text("Session Token（可选）："), func() {
		s.formTextInput(c, &s.dynamodbSessionToken, "DynamoDB Session Token", fieldWidth, false, true)
	})
	ui.Row(c).Height(theme.RowHeight(c, 28)).Gap(0).AlignItems(ui.Center).Children(func() {
		connectionFormCheckbox(c, &s.connectionSavePassword, "保存 DynamoDB 凭据", s.credentialVault == nil)
	})
}

func (s *State) advanceDynamoDBOptions(p *connections.Profile) error {
	values := []*int{&p.DynamoDBOptions.ConnectTimeoutSeconds, &p.DynamoDBOptions.RequestTimeoutSeconds}
	labels := []string{"DynamoDB 连接超时", "DynamoDB 请求超时"}
	for i, target := range values {
		n, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[i]))
		limit := 120
		if i == 1 {
			limit = 600
		}
		if err != nil || n < 1 || n > limit {
			return fieldError(labels[i], "高级", "请检查 DynamoDB 超时设置")
		}
		*target = n
	}
	return nil
}

func (s *State) dynamodbOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" && tab != "SSL" {
		return false
	}
	formWidth := connectionScaledFormWidth(c, width)
	labelWidth, fieldWidth := connectionFormLabelWidth, formWidth-connectionFormLabelWidth
	theme.Form(c, formWidth, func() {
		if tab == "高级" {
			s.editorInputRow(c, "连接超时（秒）", "DynamoDB 连接超时", &s.engineNumbers[0], labelWidth, 120)
			s.editorInputRow(c, "请求超时（秒）", "DynamoDB 请求超时", &s.engineNumbers[1], labelWidth, 120)
			return
		}
		ui.Text(c, locales.Text("DynamoDB TLS 使用 HTTPS 端点并校验证书；HTTP 仅适用于本地兼容服务。"))
		s.nativeTLSFile(c, "CA 证书", "DynamoDB CA 证书", &s.connectionDraft.DynamoDBOptions.CAFile, DynamoDBCAFile, fieldWidth)
		s.editorInputRow(c, "证书服务器名", "DynamoDB 证书服务器名", &s.connectionDraft.DynamoDBOptions.ServerName, labelWidth, fieldWidth)
	})
	return true
}

func (s *State) validateDynamoDBDraft(p connections.Profile) error {
	if _, err := connections.DynamoDBProfileConfig(p); err != nil {
		return fieldError("DynamoDB TLS 模式", "常规", "请检查 DynamoDB 端点、区域和认证设置")
	}
	if s.connectionSecret != "" {
		if err := connections.ValidateDynamoDBSecrets(s.connectionSecret, s.dynamodbSessionToken); err != nil {
			return fieldError("DynamoDB Secret Access Key", "常规", "请检查 DynamoDB 凭据")
		}
	} else if s.dynamodbSessionToken != "" {
		return fieldError("DynamoDB Secret Access Key", "常规", "请检查 DynamoDB 凭据")
	}
	return nil
}
