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

func (s *State) editorAccessFields(c *ui.Context, labelWidth, fieldWidth float32) {
	a := &s.connectionDraft.AccessOptions
	s.existingFileField(c, fieldWidth, AccessMainFile)
	s.managedLoginFields(c, labelWidth, fieldWidth, &s.accessDriverChoice, &a.DriverVersion, &a.DriverSHA256, "Access 驱动包", AccessDriverPackageFile, s.selectAccessDriver)
	ui.Text(c, locales.Text("请选择已有的 .mdb 或 .accdb 文件。用户名和密码可选。")).Wrap()
}

func (s *State) selectAccessDriver(d connections.ManagedDriver) {
	if d.Key != "access" || !d.Supports("access") || d.JDBCClass != "" {
		s.driverWork.message = "驱动包不包含 Access 驱动。"
		return
	}
	s.cancelMySQLConnectionTest()
	a := &s.connectionDraft.AccessOptions
	a.DriverVersion, a.DriverSHA256, a.DriverDirectory = d.Version, d.SHA256, d.Directory
	s.accessDriverChoice, s.driverWork.message = d.Version, ""
}

var accessTimeoutLabels = [2]string{"Access 连接超时（秒）", "Access 查询超时（秒）"}

func (s *State) accessOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" {
		return false
	}
	theme.Form(c, connectionScaledFormWidth(c, width), func() {
		for i, label := range accessTimeoutLabels {
			s.editorInputRow(c, strings.TrimPrefix(label, "Access "), label, &s.accessNumbers[i], connectionFormLabelWidth, 120)
		}
	})
	return true
}

func (s *State) validateAccessDraft(p connections.Profile) (connections.Profile, error) {
	a := &p.AccessOptions
	for i, v := range []*int{&a.ConnectTimeoutSeconds, &a.QueryTimeoutSeconds} {
		n, e := strconv.Atoi(strings.TrimSpace(s.accessNumbers[i]))
		if e != nil || i == 0 && (n < 1 || n > 300) || i == 1 && (n < 0 || n > 3600) {
			return p, fieldError(accessTimeoutLabels[i], "高级", "请检查 Access 超时设置")
		}
		*v = n
	}
	if a.DriverVersion == "" || a.DriverSHA256 == "" {
		return p, fieldError("Access 驱动包", "常规", "请选择或导入已安装的 Access 驱动包")
	}
	if !utf8.ValidString(s.connectionSecret) || len(s.connectionSecret) > 65536 || strings.ContainsRune(s.connectionSecret, 0) {
		return p, fieldError("连接密码", "常规", "请检查 Access 凭据")
	}
	checked, err := connections.NormalizeProfile(p)
	if err != nil {
		return p, fieldError("数据库文件", "常规", "请检查 Access 文件路径和用户名")
	}
	return checked, nil
}
