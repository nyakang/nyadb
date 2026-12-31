package connectioneditor

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) editorPhoenixFields(c *ui.Context, labelWidth, fieldWidth float32) {
	a := &s.connectionDraft.PhoenixOptions
	mode := "ZooKeeper"
	if a.Mode == connections.PhoenixQueryServer {
		mode = "Query Server"
	}
	old := mode
	theme.Field(c, locales.Text("连接模式："), func() {
		connectionFormSelect(c, &mode, []string{"ZooKeeper", "Query Server"}, "Phoenix 连接模式", fieldWidth, s.DriverBusy())
	})
	if old != mode {
		s.switchPhoenixMode(mode == "Query Server")
	}
	s.managedDriverFields(c, fieldWidth, &s.phoenixDriverChoice, &a.DriverVersion, &a.DriverSHA256, "Phoenix 驱动包", PhoenixDriverPackageFile, s.selectPhoenixDriver)
	ui.Text(c, locales.Text("当前仅支持未加密、无认证的 Phoenix 连接。ZooKeeper 使用 /hbase，Query Server 使用 HTTP 和 Protobuf。")).Wrap()
}

func (s *State) selectPhoenixDriver(d connections.ManagedDriver) {
	if !s.matchesPhoenixDriver(d) {
		s.driverWork.message = "驱动包与当前 Phoenix 模式不匹配。"
		return
	}
	s.cancelMySQLConnectionTest()
	a := &s.connectionDraft.PhoenixOptions
	a.DriverVersion, a.DriverSHA256, a.DriverDirectory = d.Version, d.SHA256, d.Directory
	s.phoenixDriverChoice, s.driverWork.message = d.Version, ""
}

var phoenixTimeoutLabels = [2]string{"Phoenix 连接超时（秒）", "Phoenix 查询超时（秒）"}

func (s *State) phoenixOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" {
		return false
	}
	theme.Form(c, connectionScaledFormWidth(c, width), func() {
		for i, label := range phoenixTimeoutLabels {
			s.editorInputRow(c, strings.TrimPrefix(label, "Phoenix "), label, &s.phoenixNumbers[i], connectionFormLabelWidth, 120)
		}
	})
	return true
}

func (s *State) validatePhoenixDraft(p connections.Profile) (connections.Profile, error) {
	a := &p.PhoenixOptions
	for i, v := range []*int{&a.ConnectTimeoutSeconds, &a.QueryTimeoutSeconds} {
		n, e := strconv.Atoi(strings.TrimSpace(s.phoenixNumbers[i]))
		if e != nil || i == 0 && (n < 1 || n > 300) || i == 1 && (n < 0 || n > 3600) {
			return p, fieldError(phoenixTimeoutLabels[i], "高级", "请检查 Phoenix 超时设置")
		}
		*v = n
	}
	if a.DriverVersion == "" || a.DriverSHA256 == "" {
		return p, fieldError("Phoenix 驱动包", "常规", "请选择或导入已安装的 Phoenix 驱动包")
	}
	checked, err := connections.NormalizeProfile(p)
	if err != nil {
		return p, fieldError("主机", "常规", "请检查 Phoenix 主机和端口")
	}
	return checked, nil
}

func (s *State) matchesPhoenixDriver(d connections.ManagedDriver) bool {
	return d.Key == "phoenix" && d.Supports("phoenix") && d.JDBCClass == s.connectionDraft.PhoenixOptions.DriverClass()
}

func (s *State) switchPhoenixMode(thin bool) {
	mode, port := connections.PhoenixDirect, "2181"
	if thin {
		mode, port = connections.PhoenixQueryServer, "8765"
	}
	a := &s.connectionDraft.PhoenixOptions
	if a.Mode == mode {
		return
	}
	s.cancelMySQLConnectionTest()
	s.cancelDriverWork()
	s.engineFileVersion++
	if s.connectionPort == "2181" || s.connectionPort == "8765" {
		s.connectionPort = port
	}
	a.Mode, a.DriverVersion, a.DriverSHA256 = mode, "", ""
	s.phoenixDriverChoice, s.driverWork.message = "未选择驱动包", ""
}
