package connectioneditor

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) initializeHBaseInputs() {
	o := s.connectionDraft.HBaseOptions
	s.engineNumbers = [4]string{strconv.Itoa(o.ConnectTimeoutSeconds), strconv.Itoa(o.QueryTimeoutSeconds), "", ""}
	s.hbaseCAFile = o.CAFile
	s.hbaseClientCertFile = o.ClientCertFile
	s.hbaseClientKeyFile = o.ClientKeyFile
	s.hbaseServerName = o.ServerName
}

func (s *State) advanceHBaseOptions(p *connections.Profile) error {
	o := &p.HBaseOptions
	for i, target := range []*int{&o.ConnectTimeoutSeconds, &o.QueryTimeoutSeconds} {
		n, err := strconv.Atoi(strings.TrimSpace(s.engineNumbers[i]))
		if err != nil {
			return fieldError("HBase 连接参数", "高级", "请输入有效范围内的整数")
		}
		*target = n
	}
	o.CAFile = strings.TrimSpace(s.hbaseCAFile)
	o.ClientCertFile = strings.TrimSpace(s.hbaseClientCertFile)
	o.ClientKeyFile = strings.TrimSpace(s.hbaseClientKeyFile)
	o.ServerName = strings.TrimSpace(s.hbaseServerName)
	checked, err := connections.NormalizeHBaseOptions(*o)
	*o = checked
	return err
}

func (s *State) hbaseOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" {
		if tab == "SSL" {
			theme.Form(c, connectionScaledFormWidth(c, width), func() {
				connectionFormSelect(c, &s.connectionDraft.TLSMode, []string{"disable", "require", "verify-full"}, "HBase REST TLS 模式", 180, false)
				s.editorInputRow(c, "CA 证书文件", "HBase CA 证书文件", &s.hbaseCAFile, connectionFormLabelWidth, 300)
				s.editorInputRow(c, "客户端证书文件", "HBase 客户端证书文件", &s.hbaseClientCertFile, connectionFormLabelWidth, 300)
				s.editorInputRow(c, "客户端私钥文件", "HBase 客户端私钥文件", &s.hbaseClientKeyFile, connectionFormLabelWidth, 300)
				s.editorInputRow(c, "服务器名称", "HBase TLS 服务器名称", &s.hbaseServerName, connectionFormLabelWidth, 180)
				connectionFormCheckbox(c, &s.connectionDraft.HBaseOptions.InsecureSkipVerify, "跳过 TLS 证书校验", s.connectionDraft.TLSMode == "verify-full")
				ui.Text(c, locales.Text("require 默认只保证加密传输。提供 CA 文件后会校验证书链，verify-full 还会校验服务器名称。"))
			})
			return true
		}
		return false
	}
	theme.Form(c, connectionScaledFormWidth(c, width), func() {
		s.editorInputRow(c, "连接超时（秒）", "连接超时（秒）", &s.engineNumbers[0], connectionFormLabelWidth, 120)
		s.editorInputRow(c, "查询超时（秒）", "查询超时（秒）", &s.engineNumbers[1], connectionFormLabelWidth, 120)
		connectionFormCheckbox(c, &s.connectionDraft.HBaseOptions.ReadOnly, "只读模式", false)
	})
	return true
}
