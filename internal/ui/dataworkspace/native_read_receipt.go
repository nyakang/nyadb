package dataworkspace

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) nativeDataReadNotice(c *ui.Context, d *Document) {
	if d.nativeExportReceipt.JSON != "" && ui.Button(c, locales.Text("原始导出失败回执")).Clicked() {
		d.nativeExportReceipt.Open = true
	}
	if d.nativeReadFailure.JSON != "" && ui.Button(c, locales.Text("原始读取失败回执")).Clicked() {
		d.nativeReadFailure.Open = true
	}
	if d.page == nil {
		return
	}
	p := d.page
	if p.ReadNotice != "" {
		ui.Text(c, locales.Text(p.ReadNotice)).Padding(2, 6).FontSize(theme.Font(c, theme.SmallFontSize)).SingleLine().Tooltip(locales.Text(p.ReadNotice))
	}
	if p.ReadWarning != "" {
		ui.Text(c, locales.Text("服务器返回警告；结果可能不完整，请查看原始读取回执。")).Padding(2, 6).TextColor(theme.Colors(c).Warning).SingleLine().Tooltip(nativeWriteReceiptPreview(locales.Text(p.ReadWarning)))
	}
	if p.NativeReadJSON != "" && ui.Button(c, locales.Text("原始读取回执")).Clicked() {
		// An open/exported receipt captures its original page. A later page does
		// not overwrite the dialog or the pending file operation.
		if d.nativeReadReceipt.Results == nil {
			d.nativeReadReceipt.JSON = p.NativeReadJSON
			d.nativeReadReceipt.Err = ""
		}
		d.nativeReadReceipt.Open = true
	}
}

func (s *State) nativeReadReceiptModal(c *ui.Context, d *Document) {
	if d == nil {
		return
	}
	if d.panel != nil {
		s.nativeDataEvidenceModal(c, d, &d.panel.filtered.evidence, "原筛选计数回执", "保留原始筛选和计数回执；后续筛选不会修改此记录。", "filtered-count.json")
	}
	s.nativeDataEvidenceModal(c, d, &d.nativeReadReceipt, "原始读取回执", "保留原始来源、返回字段和诊断；后续读取不会修改此回执。", "read-receipt.json")
}

func (s *State) nativeDataEvidenceModal(c *ui.Context, d *Document, evidence *nativeWriteReceiptState, title, hint, filename string) {
	if d == nil || d.closed || !evidence.Open || evidence.JSON == "" {
		return
	}
	raw := evidence.JSON
	theme.Modal(c, &evidence.Open, func() {
		ui.Column(c).Width(720).MaxWidthPercent(95).Gap(8).Children(func() {
			ui.Text(c, locales.Text(title))
			ui.Text(c, locales.Text(hint))
			preview := nativeWriteReceiptPreview(raw)
			ui.TextArea(c, &preview).ReadOnly(true).FillWidth().Height(280)
			if evidence.Err != "" {
				ui.Text(c, evidence.Err).TextColor(theme.Colors(c).Error)
			}
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c, locales.Text("复制完整回执")).Clicked() {
					c.WriteClipboard(raw)
				}
				if ui.Button(c, locales.Text("导出完整回执")).Disabled(evidence.Results != nil).Clicked() {
					s.exportDataNativeEvidence(c.Services(), d, evidence, mygo.Dialog.Save, "导出完整回执", filename)
				}
				if ui.Button(c, locales.Text("关闭")).Clicked() {
					evidence.Open = false
				}
			})
		})
	})
}
