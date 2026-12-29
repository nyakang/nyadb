package connectioneditor

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) initializeIoTDBInputs() {
	o := s.connectionDraft.IoTDBOptions
	s.engineNumbers = [4]string{strconv.Itoa(o.ConnectTimeoutSeconds), strconv.Itoa(o.QueryTimeoutSeconds), strconv.Itoa(o.MaxConnections), strconv.Itoa(o.SQLMaxConnections)}
	s.sqlMaxConnections = strconv.Itoa(o.FetchSize)
	s.iotdbRetryMax = strconv.Itoa(o.ConnectRetryMax)
	s.iotdbTimeZone = o.TimeZone
	s.iotdbNodeURLs = strings.Join(o.NodeURLs, ",")
	s.iotdbCAFile = o.CAFile
	s.iotdbClientCertFile = o.ClientCertFile
	s.iotdbClientKeyFile = o.ClientKeyFile
	s.iotdbServerName = o.ServerName
}

func (s *State) advanceIoTDBOptions(p *connections.Profile) error {
	o := &p.IoTDBOptions
	values := []*int{&o.ConnectTimeoutSeconds, &o.QueryTimeoutSeconds, &o.MaxConnections, &o.SQLMaxConnections}
	for i, target := range values {
		n, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[i]))
		if err != nil {
			return fieldError("IoTDB 连接参数", "高级", "请输入有效范围内的整数")
		}
		*target = n
	}
	fetch, err := strconv.Atoi(strings.TrimSpace(s.sqlMaxConnections))
	if err != nil {
		return fieldError("IoTDB 批量行数", "高级", "请输入有效范围内的整数")
	}
	o.FetchSize = fetch
	retry, err := strconv.Atoi(strings.TrimSpace(s.iotdbRetryMax))
	if err != nil {
		return fieldError("IoTDB 连接参数", "高级", "请输入有效范围内的整数")
	}
	o.ConnectRetryMax = retry
	o.TimeZone = strings.TrimSpace(s.iotdbTimeZone)
	o.CAFile = strings.TrimSpace(s.iotdbCAFile)
	o.ClientCertFile = strings.TrimSpace(s.iotdbClientCertFile)
	o.ClientKeyFile = strings.TrimSpace(s.iotdbClientKeyFile)
	o.ServerName = strings.TrimSpace(s.iotdbServerName)
	if strings.TrimSpace(s.iotdbNodeURLs) == "" {
		o.NodeURLs = nil
	} else {
		o.NodeURLs = strings.Split(s.iotdbNodeURLs, ",")
	}
	checked, err := connections.NormalizeIoTDBOptions(*o)
	*o = checked
	return err
}

func (s *State) iotdbOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" {
		if tab == "SSL" {
			theme.Form(c, connectionScaledFormWidth(c, width), func() {
				connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"disable", "require", "verify-full"}, "IoTDB TLS 模式", 180, false)
				s.iotdbTLSFile(c, "CA 证书文件", "IoTDB CA 证书文件", &s.iotdbCAFile, IoTDBCAFile, 300)
				s.iotdbTLSFile(c, "客户端证书文件", "IoTDB 客户端证书文件", &s.iotdbClientCertFile, IoTDBCertificateFile, 300)
				s.iotdbTLSFile(c, "客户端私钥文件", "IoTDB 客户端私钥文件", &s.iotdbClientKeyFile, IoTDBKeyFile, 300)
				s.editorInputRow(c, "服务器名称", "IoTDB TLS 服务器名称", &s.iotdbServerName, connectionFormLabelWidth, 180)
				connectionFormCheckbox(c, &s.connectionDraft.IoTDBOptions.InsecureSkipVerify, "跳过 TLS 证书校验", s.connectionDraft.TLSMode == "verify-full")
				ui.Text(c, locales.Text("require 和 verify-full 默认校验证书链。只有勾选跳过校验时才关闭证书验证。"))
			})
			return true
		}
		return false
	}
	formWidth := connectionScaledFormWidth(c, width)
	theme.Form(c, formWidth, func() {
		connectionFormSelect(c, &s.connectionDraft.IoTDBOptions.Dialect, []string{"tree", "table"}, "IoTDB SQL 模式", 180, false)
		for i, label := range []string{"连接超时（秒）", "查询超时（秒）", "后台连接上限", "SQL 会话上限"} {
			s.editorInputRow(c, label, label, &s.engineNumbers[i], connectionFormLabelWidth, 120)
		}
		s.editorInputRow(c, "批量行数", "IoTDB 批量行数", &s.sqlMaxConnections, connectionFormLabelWidth, 120)
		s.editorInputRow(c, "连接重试次数", "IoTDB 连接重试次数", &s.iotdbRetryMax, connectionFormLabelWidth, 120)
		s.editorInputRow(c, "时区", "IoTDB 时区", &s.iotdbTimeZone, connectionFormLabelWidth, 180)
		s.editorInputRow(c, "集群节点（逗号分隔）", "IoTDB 集群节点", &s.iotdbNodeURLs, connectionFormLabelWidth, 260)
		connectionFormCheckbox(c, &s.connectionDraft.IoTDBOptions.EnableCompression, "启用 RPC 压缩", false)
		connectionFormCheckbox(c, &s.connectionDraft.IoTDBOptions.ReadOnly, "只读模式", false)
	})
	return true
}

func (s *State) iotdbTLSFile(c *ui.Context, caption, label string, value *string, kind EngineFile, width float32) {
	theme.Field(c, locales.Text(caption), func() {
		ui.Row(c).Gap(connectionFormBrowseGap).Grow(1).MinWidth(0).AlignItems(ui.Center).Children(func() {
			s.formTextInput(c, value, label, width-connectionFormBrowseSize-connectionFormBrowseGap, false, false)
			connectionFormBrowse(c, "选择 "+label, s.engineFilePicker == nil || s.connectionDraft.TLSMode == "disable", func() {
				if s.engineFilePicker != nil {
					s.engineFilePicker(kind, -1, s.engineFileVersion)
				}
			})
		})
	})
}
