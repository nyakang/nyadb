package dataworkspace

import (
	"errors"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) rememberExportFailure(d *Document, err error) {
	var failure *contract.DataExportError
	if d == nil || d.closed || !errors.As(err, &failure) || failure.Object != d.object || failure.NativeJSON == "" {
		return
	}
	d.nativeExportReceipt.JSON = failure.NativeJSON
	// A later successful read/export cannot erase the original failed export.
}

func dataExportErrorText(err error) string {
	var failure *contract.DataExportError
	if !errors.As(err, &failure) {
		return err.Error()
	}
	return dataExportFailureText(failure.Reason)
}

func dataExportFailureText(reason string) string {
	message := "读取导出数据失败；请查看原始导出失败回执。"
	switch reason {
	case "session_expired":
		message = "原数据库会话已失效，请关闭向导后重新打开"
	case "source_changed":
		message = "导出期间来源定义已变化；请刷新后重新导出。"
	case "schema_changed":
		message = "导出期间返回字段已变化；请刷新后重新导出。"
	case "incomplete":
		message = "服务器未返回完整导出数据；请查看原始导出失败回执。"
	case "cancelled":
		message = "导出已取消或超时；原始读取结果保留在失败回执中。"
	case "sink_failed":
		message = "输出导出数据失败；请查看原始导出失败回执。"
	}
	return locales.Text(message)
}

func dataTransferErrorText(tr *mysqlDataTransferState) string {
	if tr.ExportFailureReason != "" {
		return dataExportFailureText(tr.ExportFailureReason)
	}
	return tr.Err
}

func (s *State) nativeExportReceiptModal(c *ui.Context, d *Document) {
	if d == nil {
		return
	}
	s.nativeDataEvidenceModal(c, d, &d.nativeExportReceipt, "原始导出失败回执", "保留最近一次失败导出的原始请求、来源和诊断；后续读取不会修改此回执。", "export-failure.json")
}

func (s *State) exportFailureActions(c *ui.Context, d *Document) {
	raw := d.transfer.ExportFailureJSON
	if raw == "" {
		return
	}
	ui.Row(c).Gap(8).Wrap().Children(func() {
		if ui.Button(c, locales.Text("复制完整导出失败回执")).Clicked() {
			c.WriteClipboard(raw)
		}
		if ui.Button(c, locales.Text("导出完整导出失败回执")).Disabled(d.transfer.ReceiptExport.Results != nil).Clicked() {
			d.transfer.ReceiptExport.JSON = raw
			picker := d.transfer.SaveDialog
			if picker == nil {
				picker = mygo.Dialog.Save
			}
			s.exportDataNativeEvidence(c.Services(), d, &d.transfer.ReceiptExport, picker, "导出完整回执", "export-failure.json")
		}
	})
	if d.transfer.ReceiptExport.Err != "" {
		ui.Text(c, d.transfer.ReceiptExport.Err).TextColor(theme.Colors(c).Error)
	}
}
