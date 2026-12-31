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

func (s *State) editorKylinFields(c *ui.Context, labelWidth, fieldWidth float32) {
	a := &s.connectionDraft.KylinOptions
	s.editorInputRow(c, "项目：", "Kylin 项目", &s.connectionDraft.Database, labelWidth, fieldWidth)
	s.managedLoginFields(c, labelWidth, fieldWidth, &s.kylinDriverChoice, &a.DriverVersion, &a.DriverSHA256, "Kylin 驱动包", KylinDriverPackageFile, s.selectKylinDriver)
	ui.Text(c, locales.Text("Kylin 当前仅支持未加密连接。选择模式不会切换 SQL 默认模式，请使用模式名限定表名。")).Wrap()
}

func (s *State) selectKylinDriver(d connections.ManagedDriver) {
	if d.Key != "kylin" || !d.Supports("kylin") || d.JDBCClass != "" {
		s.driverWork.message = "驱动包不包含 Kylin 驱动。"
		return
	}
	s.cancelMySQLConnectionTest()
	a := &s.connectionDraft.KylinOptions
	a.DriverVersion, a.DriverSHA256, a.DriverDirectory = d.Version, d.SHA256, d.Directory
	s.kylinDriverChoice, s.driverWork.message = d.Version, ""
}

var kylinTimeoutLabels = [2]string{"Kylin 连接超时（秒）", "Kylin 查询超时（秒）"}

func (s *State) kylinOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" {
		return false
	}
	theme.Form(c, connectionScaledFormWidth(c, width), func() {
		for i, label := range kylinTimeoutLabels {
			s.editorInputRow(c, strings.TrimPrefix(label, "Kylin "), label, &s.kylinNumbers[i], connectionFormLabelWidth, 120)
		}
	})
	return true
}

func (s *State) validateKylinDraft(p connections.Profile) (connections.Profile, error) {
	a := &p.KylinOptions
	for i, v := range []*int{&a.ConnectTimeoutSeconds, &a.QueryTimeoutSeconds} {
		n, e := strconv.Atoi(strings.TrimSpace(s.kylinNumbers[i]))
		if e != nil || i == 0 && (n < 1 || n > 300) || i == 1 && (n < 0 || n > 3600) {
			return p, fieldError(kylinTimeoutLabels[i], "高级", "请检查 Kylin 超时设置")
		}
		*v = n
	}
	if a.DriverVersion == "" || a.DriverSHA256 == "" {
		return p, fieldError("Kylin 驱动包", "常规", "请选择或导入已安装的 Kylin 驱动包")
	}
	if !utf8.ValidString(s.connectionSecret) || len(s.connectionSecret) > 65536 || strings.ContainsRune(s.connectionSecret, 0) {
		return p, fieldError("连接密码", "常规", "请检查 Kylin 凭据")
	}
	checked, err := connections.NormalizeProfile(p)
	if err != nil {
		return p, fieldError("Kylin 项目", "常规", "请检查 Kylin 主机、项目和用户名")
	}
	return checked, nil
}
