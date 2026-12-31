package connectioneditor

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) editorDB2Fields(c *ui.Context, labelWidth, fieldWidth float32) {
	a := &s.connectionDraft.DB2Options
	s.editorInputRow(c, "数据库：", "Db2 数据库", &s.connectionDraft.Database, labelWidth, fieldWidth)
	s.managedLoginFields(c, labelWidth, fieldWidth, &s.db2DriverChoice, &a.DriverVersion, &a.DriverSHA256, "Db2 驱动包", DB2DriverPackageFile, s.selectDB2Driver)
	ui.Text(c, locales.Text("可在高级设置中配置 Db2 TLS。请使用服务器对应的端口。")).Wrap()
	schemaAgentTLSHint(c, s.connectionDraft.TLSMode)
}

func (s *State) selectDB2Driver(d connections.ManagedDriver) {
	if d.Key != "db2" || !d.Supports("db2") || d.JDBCClass != "" {
		s.driverWork.message = "驱动包不包含 Db2 驱动。"
		return
	}
	s.cancelMySQLConnectionTest()
	a := &s.connectionDraft.DB2Options
	a.DriverVersion, a.DriverSHA256, a.DriverDirectory = d.Version, d.SHA256, d.Directory
	s.db2DriverChoice, s.driverWork.message = d.Version, ""
}

var db2TimeoutLabels = [2]string{"Db2 连接超时（秒）", "Db2 查询超时（秒）"}

func (s *State) db2Options(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" {
		return false
	}
	theme.Form(c, connectionScaledFormWidth(c, width), func() {
		p := &s.connectionDraft
		old := p.TLSMode
		theme.Field(c, locales.Text("TLS 模式："), func() {
			connectionFormSelect(c, &p.TLSMode, []string{"disable", "verify-full", "verify-ca"}, "Db2 TLS 模式", 180, false)
		})
		if old != p.TLSMode {
			s.cancelMySQLConnectionTest()
			s.engineFileVersion++
			if p.TLSMode == "disable" {
				p.DB2Options.CertificateFile = ""
			}
		}
		schemaAgentTLSHint(c, p.TLSMode)
		if p.TLSMode != "disable" {
			s.nativeTLSFile(c, "服务器证书", "Db2 服务器证书", &p.DB2Options.CertificateFile, DB2ServerCertificateFile, connectionFormMaxWidth-connectionFormLabelWidth)
		}
		for i, label := range db2TimeoutLabels {
			s.editorInputRow(c, strings.TrimPrefix(label, "Db2 "), label, &s.db2Numbers[i], connectionFormLabelWidth, 120)
		}
	})
	return true
}

func (s *State) validateDB2Draft(p connections.Profile) (connections.Profile, error) {
	a := &p.DB2Options
	for i, v := range []*int{&a.ConnectTimeoutSeconds, &a.QueryTimeoutSeconds} {
		n, e := strconv.Atoi(strings.TrimSpace(s.db2Numbers[i]))
		if e != nil || i == 0 && (n < 1 || n > 300) || i == 1 && (n < 0 || n > 3600) {
			return p, fieldError(db2TimeoutLabels[i], "高级", "请检查 Db2 超时设置")
		}
		*v = n
	}
	if !connections.ValidDB2CertificateFile(a.CertificateFile) {
		return p, fieldError("Db2 服务器证书", "高级", "请填写有效的 Db2 证书绝对路径或留空")
	}
	if a.DriverVersion == "" || a.DriverSHA256 == "" {
		return p, fieldError("Db2 驱动包", "常规", "请选择或导入已安装的 Db2 驱动包")
	}
	if !utf8.ValidString(s.connectionSecret) || len(s.connectionSecret) > 65536 || strings.ContainsRune(s.connectionSecret, 0) {
		return p, fieldError("连接密码", "常规", "请检查 Db2 凭据")
	}
	checked, err := connections.NormalizeProfile(p)
	if err != nil {
		return p, fieldError("Db2 数据库", "常规", "请检查 Db2 主机、数据库名和用户名")
	}
	return checked, nil
}
