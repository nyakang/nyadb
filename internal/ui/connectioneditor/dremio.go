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

func (s *State) editorDremioFields(c *ui.Context, labelWidth, fieldWidth float32) {
	a := &s.connectionDraft.DremioOptions
	mode := "Legacy JDBC"
	if a.Mode == connections.DremioFlight {
		mode = "Arrow Flight SQL"
	}
	old := mode
	theme.Field(c, locales.Text("连接模式："), func() {
		connectionFormSelect(c, &mode, []string{"Legacy JDBC", "Arrow Flight SQL"}, "Dremio 连接模式", fieldWidth, s.DriverBusy())
	})
	if old != mode {
		s.switchDremioMode(mode == "Arrow Flight SQL")
	}
	s.managedLoginFields(c, labelWidth, fieldWidth, &s.dremioDriverChoice, &a.DriverVersion, &a.DriverSHA256, "Dremio 驱动包", DremioDriverPackageFile, s.selectDremioDriver)
	ui.Text(c, locales.Text("Dremio 当前仅支持未加密直连。请仅在可信网络中使用。")).Wrap()
}

func (s *State) selectDremioDriver(d connections.ManagedDriver) {
	if !s.matchesDremioDriver(d) {
		s.driverWork.message = "驱动包与当前 Dremio 模式不匹配。"
		return
	}
	s.cancelMySQLConnectionTest()
	a := &s.connectionDraft.DremioOptions
	a.DriverVersion, a.DriverSHA256, a.DriverDirectory = d.Version, d.SHA256, d.Directory
	s.dremioDriverChoice, s.driverWork.message = d.Version, ""
}

var dremioTimeoutLabels = [2]string{"Dremio 连接超时（秒）", "Dremio 查询超时（秒）"}

func (s *State) dremioOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" {
		return false
	}
	theme.Form(c, connectionScaledFormWidth(c, width), func() {
		for i, label := range dremioTimeoutLabels {
			s.editorInputRow(c, strings.TrimPrefix(label, "Dremio "), label, &s.dremioNumbers[i], connectionFormLabelWidth, 120)
		}
	})
	return true
}

func (s *State) validateDremioDraft(p connections.Profile) (connections.Profile, error) {
	a := &p.DremioOptions
	for i, v := range []*int{&a.ConnectTimeoutSeconds, &a.QueryTimeoutSeconds} {
		n, e := strconv.Atoi(strings.TrimSpace(s.dremioNumbers[i]))
		if e != nil || i == 0 && (n < 1 || n > 300) || i == 1 && (n < 0 || n > 3600) {
			return p, fieldError(dremioTimeoutLabels[i], "高级", "请检查 Dremio 超时设置")
		}
		*v = n
	}
	if a.DriverVersion == "" || a.DriverSHA256 == "" {
		return p, fieldError("Dremio 驱动包", "常规", "请选择或导入已安装的 Dremio 驱动包")
	}
	if !utf8.ValidString(s.connectionSecret) || len(s.connectionSecret) > 65536 || strings.ContainsRune(s.connectionSecret, 0) {
		return p, fieldError("连接密码", "常规", "请检查 Dremio 凭据")
	}
	checked, err := connections.NormalizeProfile(p)
	if err != nil {
		return p, fieldError("用户名", "常规", "请检查 Dremio 主机和用户名")
	}
	return checked, nil
}

func (s *State) matchesDremioDriver(d connections.ManagedDriver) bool {
	return d.Key == "dremio" && d.Supports("dremio") && d.JDBCClass == s.connectionDraft.DremioOptions.DriverClass()
}

func (s *State) switchDremioMode(flight bool) {
	mode, port := connections.DremioLegacy, "31010"
	if flight {
		mode, port = connections.DremioFlight, "32010"
	}
	a := &s.connectionDraft.DremioOptions
	if a.Mode == mode {
		return
	}
	s.cancelMySQLConnectionTest()
	s.cancelDriverWork()
	s.engineFileVersion++
	if s.connectionPort == "31010" || s.connectionPort == "32010" {
		s.connectionPort = port
	}
	a.Mode, a.DriverVersion, a.DriverSHA256 = mode, "", ""
	s.dremioDriverChoice, s.driverWork.message = "未选择驱动包", ""
}
