package connectioneditor

import (
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) clickHouseTLSFile(c *ui.Context, caption, label string, value *string, kind EngineFile, width float32) {
	s.nativeTLSFile(c, caption, label, value, kind, width)
}

func (s *State) nativeTLSFile(c *ui.Context, caption, label string, value *string, kind EngineFile, width float32) {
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
