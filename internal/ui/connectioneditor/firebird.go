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

var firebirdNumberLabels = []string{"Firebird 连接超时（秒）", "Firebird 查询超时（秒）", "Firebird 连接上限", "Firebird 元数据保留连接", "Firebird 连接等待（毫秒）"}

func (s *State) initializeFirebirdInputs() {
	a := s.connectionDraft.FirebirdOptions
	for i, n := range []int{a.ConnectTimeoutSeconds, a.QueryTimeoutSeconds, a.MaxConnections, a.MetadataReserve, a.PoolWaitMillis} {
		s.firebirdNumbers[i] = strconv.Itoa(n)
	}
	s.firebirdDialectChoice = strconv.Itoa(a.SQLDialect)
	s.firebirdDriverChoice = a.DriverVersion
}
func (s *State) editorFirebirdFields(c *ui.Context, labelWidth, fieldWidth float32) {
	a := &s.connectionDraft.FirebirdOptions
	s.editorInputRow(c, "数据库路径或别名：", "Firebird 数据库路径或别名", &s.connectionDraft.Database, labelWidth, fieldWidth)
	s.editorInputRow(c, "用户名：", "用户名", &s.connectionDraft.Username, labelWidth, fieldWidth)
	theme.Field(c, locales.Text("密码："), func() { s.formTextInput(c, &s.connectionSecret, "连接密码", fieldWidth, false, true) })
	ui.Row(c).Height(theme.RowHeight(c, 28)).Children(func() { connectionFormCheckbox(c, &s.connectionSavePassword, "保存凭据", s.credentialVault == nil) })
	versions := []string{"未选择驱动包"}
	for _, d := range s.driverWork.packages {
		versions = append(versions, d.Version)
	}
	if s.firebirdDriverChoice == "" {
		s.firebirdDriverChoice = versions[0]
	}
	old := s.firebirdDriverChoice
	theme.Field(c, locales.Text("驱动包："), func() {
		connectionFormSelect(c, &s.firebirdDriverChoice, versions, "Firebird 驱动包", fieldWidth, s.DriverBusy())
	})
	if old != s.firebirdDriverChoice {
		if s.firebirdDriverChoice == versions[0] {
			s.cancelMySQLConnectionTest()
			a.DriverVersion, a.DriverSHA256 = "", ""
		} else {
			for _, d := range s.driverWork.packages {
				if d.Version == s.firebirdDriverChoice {
					s.selectFirebirdDriver(d)
					break
				}
			}
		}
	}
	ui.Row(c).Gap(8).Children(func() {
		if ui.Button(c, locales.Text("刷新驱动包")).Disabled(s.DriverBusy() || s.driverPackages.List == nil).Clicked() {
			s.RefreshDriverPackages()
		}
		if ui.Button(c, locales.Text("导入驱动包")).Disabled(s.DriverBusy() || s.driverPackages.Import == nil || s.engineFilePicker == nil).Clicked() {
			s.engineFilePicker(FirebirdDriverPackageFile, -1, s.engineFileVersion)
		}
		if ui.Button(c, locales.Text("移除驱动包")).Disabled(s.DriverBusy() || s.driverPackages.Remove == nil || a.DriverVersion == "").Clicked() {
			for _, d := range s.driverWork.packages {
				if d.Version == a.DriverVersion && d.SHA256 == a.DriverSHA256 {
					copy := cloneDrivers([]connections.ManagedDriver{d})[0]
					s.prestosqlRemoveOriginal = &copy
					s.prestosqlRemoveOpen = true
					break
				}
			}
		}
	})
	if s.driverWork.message != "" {
		ui.Text(c, locales.Text(s.driverWork.message)).Width(fieldWidth).TextColor(theme.Colors(c).Error)
	}
}
func (s *State) selectFirebirdDriver(d connections.ManagedDriver) {
	if d.Key != "firebird" || !d.Supports("firebird") || d.JDBCClass != "" {
		s.driverWork.message = "驱动包不包含 Firebird 驱动。"
		return
	}
	a := s.connectionDraft.FirebirdOptions
	a.DriverVersion, a.DriverSHA256, a.DriverDirectory = d.Version, d.SHA256, d.Directory
	if _, e := connections.NormalizeFirebirdOptions(a); e != nil {
		s.driverWork.message = "无法读取或导入驱动包，请检查文件、包类型和安装目录。"
		return
	}
	s.cancelMySQLConnectionTest()
	s.connectionDraft.FirebirdOptions = a
	s.firebirdDriverChoice, s.driverWork.message = d.Version, ""
}
func (s *State) firebirdOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" {
		return false
	}
	formWidth := connectionScaledFormWidth(c, width)
	fieldWidth := formWidth - connectionFormLabelWidth
	a := &s.connectionDraft.FirebirdOptions
	theme.Form(c, formWidth, func() {
		s.editorInputRow(c, "角色：", "Firebird 角色", &a.Role, connectionFormLabelWidth, fieldWidth)
		s.editorInputRow(c, "字符集：", "Firebird 字符集", &a.Charset, connectionFormLabelWidth, fieldWidth)
		s.editorInputRow(c, "数据字符集：", "Firebird 数据字符集", &a.DataCharset, connectionFormLabelWidth, fieldWidth)
		theme.Field(c, locales.Text("SQL 方言："), func() {
			connectionFormSelect(c, &s.firebirdDialectChoice, []string{"3", "1"}, "Firebird SQL 方言", fieldWidth, false)
		})
		for i, label := range firebirdNumberLabels {
			s.editorInputRow(c, strings.TrimPrefix(label, "Firebird "), label, &s.firebirdNumbers[i], connectionFormLabelWidth, 120)
		}
	})
	return true
}
func (s *State) advanceFirebirdOptions(p *connections.Profile) error {
	a := &p.FirebirdOptions
	values := []*int{&a.ConnectTimeoutSeconds, &a.QueryTimeoutSeconds, &a.MaxConnections, &a.MetadataReserve, &a.PoolWaitMillis}
	minima, maxima := []int{1, 0, 2, 1, 250}, []int{300, 3600, 16, 15, 300000}
	for i, raw := range s.firebirdNumbers {
		n, e := strconv.Atoi(strings.TrimSpace(raw))
		if e != nil || n < minima[i] || n > maxima[i] {
			return fieldError(firebirdNumberLabels[i], "高级", "请检查 Firebird 超时和连接上限")
		}
		*values[i] = n
	}
	if a.MetadataReserve >= a.MaxConnections {
		return fieldError(firebirdNumberLabels[2], "高级", "请检查 Firebird 超时和连接上限")
	}
	n, e := strconv.Atoi(s.firebirdDialectChoice)
	if e != nil || n != 1 && n != 3 {
		return fieldError("Firebird SQL 方言", "高级", "请检查 Firebird 角色、字符集和方言")
	}
	a.SQLDialect = n
	if _, e = connections.NormalizeFirebirdOptions(*a); e != nil {
		return fieldError("Firebird 字符集", "高级", "请检查 Firebird 角色、字符集和方言")
	}
	if a.DriverVersion == "" || a.DriverSHA256 == "" {
		return fieldError("Firebird 驱动包", "常规", "请选择或导入已安装的 Firebird 驱动包")
	}
	return nil
}
func (s *State) validateFirebirdDraft(p connections.Profile) error {
	if _, e := connections.FirebirdProfileManagedConfig(p); e != nil {
		return fieldError("Firebird 数据库路径或别名", "常规", "请检查 Firebird 服务器和数据库路径或别名")
	}
	if !utf8.ValidString(s.connectionSecret) || len(s.connectionSecret) > 65536 || strings.ContainsRune(s.connectionSecret, 0) {
		return fieldError("连接密码", "常规", "请检查 Firebird 凭据")
	}
	return nil
}
