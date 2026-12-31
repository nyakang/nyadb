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

func (s *State) editorIRISFields(c *ui.Context, labelWidth, fieldWidth float32) {
	a := &s.connectionDraft.IRISOptions
	s.editorInputRow(c, "命名空间：", "IRIS 命名空间", &s.connectionDraft.Database, labelWidth, fieldWidth)
	s.managedLoginFields(c, labelWidth, fieldWidth, &s.irisDriverChoice, &a.DriverVersion, &a.DriverSHA256, "IRIS 驱动包", IRISDriverPackageFile, s.selectIRISDriver)
	ui.Text(c, locales.Text("IRIS 当前仅支持未加密连接。选择模式不会切换 SQL 默认模式，请使用模式名限定表名。")).Wrap()
}

func (s *State) selectIRISDriver(d connections.ManagedDriver) {
	if d.Key != "iris" || !d.Supports("iris") || d.JDBCClass != "" {
		s.driverWork.message = "驱动包不包含 IRIS 驱动。"
		return
	}
	s.cancelMySQLConnectionTest()
	a := &s.connectionDraft.IRISOptions
	a.DriverVersion, a.DriverSHA256, a.DriverDirectory = d.Version, d.SHA256, d.Directory
	s.irisDriverChoice, s.driverWork.message = d.Version, ""
}

var irisTimeoutLabels = [2]string{"IRIS 连接超时（秒）", "IRIS 查询超时（秒）"}

func (s *State) irisOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" {
		return false
	}
	theme.Form(c, connectionScaledFormWidth(c, width), func() {
		for i, label := range irisTimeoutLabels {
			s.editorInputRow(c, strings.TrimPrefix(label, "IRIS "), label, &s.irisNumbers[i], connectionFormLabelWidth, 120)
		}
	})
	return true
}

func (s *State) validateIRISDraft(p connections.Profile) (connections.Profile, error) {
	a := &p.IRISOptions
	for i, v := range []*int{&a.ConnectTimeoutSeconds, &a.QueryTimeoutSeconds} {
		n, e := strconv.Atoi(strings.TrimSpace(s.irisNumbers[i]))
		if e != nil || i == 0 && (n < 1 || n > 300) || i == 1 && (n < 0 || n > 3600) {
			return p, fieldError(irisTimeoutLabels[i], "高级", "请检查 IRIS 超时设置")
		}
		*v = n
	}
	if a.DriverVersion == "" || a.DriverSHA256 == "" {
		return p, fieldError("IRIS 驱动包", "常规", "请选择或导入已安装的 IRIS 驱动包")
	}
	if !utf8.ValidString(s.connectionSecret) || len(s.connectionSecret) > 65536 || strings.ContainsRune(s.connectionSecret, 0) {
		return p, fieldError("连接密码", "常规", "请检查 IRIS 凭据")
	}
	checked, err := connections.NormalizeProfile(p)
	if err != nil {
		return p, fieldError("IRIS 命名空间", "常规", "请检查 IRIS 主机、命名空间和用户名")
	}
	return checked, nil
}
