package connectioneditor

import (
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) managedLoginFields(c *ui.Context, labelWidth, fieldWidth float32, choice, version, digest *string, label string, file EngineFile, selectDriver func(connections.ManagedDriver)) {
	s.editorInputRow(c, "用户名：", "用户名", &s.connectionDraft.Username, labelWidth, fieldWidth)
	theme.Field(c, locales.Text("密码："), func() { s.formTextInput(c, &s.connectionSecret, "连接密码", fieldWidth, false, true) })
	ui.Row(c).Height(theme.RowHeight(c, 28)).Children(func() { connectionFormCheckbox(c, &s.connectionSavePassword, "保存凭据", s.credentialVault == nil) })
	s.managedDriverFields(c, fieldWidth, choice, version, digest, label, file, selectDriver)
}
func (s *State) managedDriverFields(c *ui.Context, fieldWidth float32, choice, version, digest *string, label string, file EngineFile, selectDriver func(connections.ManagedDriver)) {
	versions := []string{"未选择驱动包"}
	for _, d := range s.driverWork.packages {
		if s.connectionDraft.Kind == connections.Phoenix && !s.matchesPhoenixDriver(d) {
			continue
		}
		if s.connectionDraft.Kind == connections.Dremio && !s.matchesDremioDriver(d) {
			continue
		}
		versions = append(versions, d.Version)
	}
	if *choice == "" {
		*choice = versions[0]
	}
	old := *choice
	theme.Field(c, locales.Text("驱动包："), func() {
		connectionFormSelect(c, choice, versions, label, fieldWidth, s.DriverBusy())
	})
	if old != *choice {
		if *choice == versions[0] {
			s.cancelMySQLConnectionTest()
			*version, *digest = "", ""
		} else {
			for _, d := range s.driverWork.packages {
				if d.Version == *choice {
					selectDriver(d)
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
			s.engineFilePicker(file, -1, s.engineFileVersion)
		}
		if ui.Button(c, locales.Text("移除驱动包")).Disabled(s.DriverBusy() || s.driverPackages.Remove == nil || *version == "").Clicked() {
			for _, d := range s.driverWork.packages {
				if d.Version == *version && d.SHA256 == *digest {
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
