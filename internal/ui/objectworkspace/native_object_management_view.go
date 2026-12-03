package objectworkspace

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func nativeObjectActionLabel(action string) string {
	switch action {
	case "rename_collection":
		return "重命名集合"
	case "drop_collection":
		return "删除集合"
	case "drop_database":
		return "删除数据库"
	}
	return "原生对象管理"
}
func (s *State) nativeObjectsView(c *ui.Context, d *Document) {
	x := d.nativeObjects
	p := theme.Colors(c)
	ui.Column(c).Fill().MinHeight(0).Background(p.App).Children(func() {
		if x.lost && !s.sessionFor(d.profileID).Connected && s.deps.NativeObjectConnection != nil {
			s.deps.NativeObjectConnection(c, d.profileID)
		}
		ui.Row(c).Padding(4, 8).Shrink(0).Children(func() {
			ui.Toolbar(c, func() {
				if ui.Button(c, locales.Text("读取原对象信息")).Disabled(!s.nativeObjectsReady(d) || x.attempted || x.showingPreview || x.guarding).Clicked() {
					s.ReadNativeObjectManagement(d, c.Services().Invalidate)
				}
				if ui.Button(c, locales.Text("预览对象操作")).Disabled(!s.nativeObjectsReady(d) || x.attempted || x.observation == nil || x.guarding).Clicked() {
					_ = s.PrepareNativeObjectManagement(d)
				}
				if ui.Button(c, locales.Text("核验原对象操作")).Disabled(!s.CanVerifyNativeObjectManagement(d)).Clicked() {
					s.VerifyNativeObjectManagement(d, c.Services().Invalidate)
				}
				if x.lost && ui.Button(c, locales.Text("恢复只读对象核验")).Disabled(!s.CanRecoverNativeObjectManagement(d)).Clicked() {
					s.RecoverNativeObjectManagement(d)
				}
				if d.loading && ui.Button(c, locales.Text("停止管理等待")).Disabled(x.cancelRequested).Clicked() {
					s.CancelNativeObjectManagement(d)
				}
			}).Label(locales.Text("原生对象管理")).Grow(1).MinWidth(0).Gap(4)
		})
		ui.Text(c, locales.Text(nativeObjectActionLabel(x.form.Action))+" · "+d.object.Catalog+" · "+d.object.Name).SingleLine().Tooltip(d.object.Catalog+" · "+d.object.Name).Padding(2, 8).Shrink(0)
		message := d.err
		if d.loading {
			message = "正在等待原对象管理请求…"
		}
		if x.cancelRequested {
			message = "正在等待原对象管理请求停止…"
		}
		if x.abandoned {
			message = "此原操作已放弃，仅供查看；请关闭此页后重新管理"
		}
		if message != "" {
			ui.Text(c, locales.Text(message)).SingleLine().Tooltip(locales.Text(message)).TextColor(p.Error).Padding(2, 8).Shrink(0)
		} else if x.status != "" {
			ui.Text(c, locales.Text(x.status)).SingleLine().Tooltip(locales.Text(x.status)).Padding(2, 8).Shrink(0)
		}
		ui.Tabs(c, &x.tab, locales.Text("管理草稿"), locales.Text("原对象信息"), locales.Text("原请求与核验证据")).FillWidth().Shrink(0)
		switch x.tab {
		case 0:
			ui.Column(c).Fill().Padding(8).Gap(8).Children(func() {
				if x.form.Action == "rename_collection" {
					destination := x.form.Destination
					theme.Field(c, locales.Text("目标集合名称"), func() {
						ui.TextInput(c, &destination).Disabled(!s.nativeObjectsReady(d) || x.attempted || x.showingPreview || x.guarding).FillWidth().Label(locales.Text("目标集合名称"))
					}).FillWidth()
					if destination != x.form.Destination {
						f := x.form
						f.Destination = destination
						s.SetNativeObjectManagementForm(d, f)
					}
				}
				ui.Text(c, locales.Text("操作按当前名称执行；预检后发生的同名替换仍可能受到影响。"))
				ui.Text(c, locales.Text("请先读取原对象信息，再预览并确认操作。"))
			})
		case 1:
			s.nativeObjectText(c, d, nativeObjectJSON(x.snapshot), "原对象信息")
		default:
			message := "未提交"
			switch x.last.State {
			case "completed":
				message = "收到原生按名称操作回执"
			case "rejected":
				message = "服务器返回原生拒绝，请保留原回执"
			case "unknown":
				message = "原执行结果未知，后续读取不能替代原回执"
			}
			ui.Text(c, locales.Text(message)).Padding(2, 8).Shrink(0)
			if x.last.HasVerification {
				message = "当前状态与原目标不一致"
				if x.last.Matched {
					message = "当前状态与预期一致，不代表原执行回执已补齐"
				}
				if !x.verificationFresh {
					message = "保留的是先前核验结果，请显式核验当前状态"
				}
				ui.Text(c, locales.Text(message)).Padding(2, 8).Shrink(0)
			}
			s.nativeObjectText(c, d, nativeObjectEvidence(x), "原请求与核验证据")
		}
		ui.Row(c).Padding(4, 8).Shrink(0).Children(func() {
			ui.Toolbar(c, func() {
				if ui.Button(c, locales.Text("复制完整对象预览")).Disabled(x.preview.Request.Path == "").Clicked() {
					c.WriteClipboard(nativeObjectPreviewText(x.preview))
				}
				if ui.Button(c, locales.Text("复制完整核验证据")).Clicked() {
					c.WriteClipboard(nativeObjectEvidence(x))
				}
				if ui.Button(c, locales.Text("导出完整回执")).Disabled(!s.CanExportNativeObjectManagement(d)).Clicked() {
					s.ExportNativeObjectManagement(d, c.Services())
				}
				if x.export != nil && ui.Button(c, locales.Text("取消导出")).Clicked() {
					s.CancelNativeObjectExport(d)
				}
				if ui.Button(c, locales.Text("返回对象列表")).Clicked() && s.deps.Back != nil {
					if !s.guardNativeObjectsLeave(d, func(ui.Services) { s.deps.Back() }) {
						s.deps.Back()
					}
				}
			}).Label(locales.Text("原对象证据操作")).Grow(1).MinWidth(0).Gap(4)
		})
		if x.exportError != "" {
			ui.Text(c, x.exportError).SingleLine().Tooltip(x.exportError).TextColor(p.Error).Padding(2, 8).Shrink(0)
		} else if x.exportPath != "" {
			ui.Text(c, locales.Text("原对象回执已保存")+" · "+x.exportPath).SingleLine().Tooltip(x.exportPath).Padding(2, 8).Shrink(0)
		}
	})
	s.nativeObjectModals(c, d)
}
func (s *State) nativeObjectText(c *ui.Context, d *Document, raw, label string) {
	text, truncated := taskPreview(raw)
	if truncated {
		ui.Text(c, locales.Text("预览已截断，可复制完整内容。")).Padding(2, 8).Shrink(0)
	}
	area := ui.TextArea(c.Key(fmt.Sprintf("native-object/%d/%d", d.id, d.nativeObjects.tab)), &text).ReadOnly(true).Label(locales.Text(label)).Fill().MinHeight(0)
	seen := ui.Local(area, "native-object-text", func() string { return "" })
	if *seen != text {
		area.SetTextSelection(0, 0)
		*seen = text
	}
}
func (s *State) nativeObjectModals(c *ui.Context, d *Document) {
	x := d.nativeObjects
	if x.showingPreview && x.plan != nil {
		theme.Modal(c, &x.showingPreview, func() {
			width, height := c.Size()
			ui.Column(c).Width(min(float32(760), width-60)).MaxHeight(height - 40).Gap(6).Children(func() {
				ui.Text(c, locales.Text("原对象操作确认")).Bold()
				ui.Text(c, locales.Text(nativeObjectActionLabel(x.preparedForm.Action))+" · "+d.object.Catalog+" · "+d.object.Name).SingleLine()
				// Put the operation and original incarnation ahead of verbose read receipts.
				text, truncated := taskPreview(nativeObjectPreviewText(x.preview))
				area := ui.TextArea(c.Key(fmt.Sprintf("native-object-preview/%d/%d", d.id, x.revision)), &text).ReadOnly(true).Label(locales.Text("完整对象操作预览")).Height(min(float32(200), height-340)).MinHeight(40)
				seen := ui.Local(area, "native-object-preview-text", func() string { return "" })
				if *seen != text {
					area.SetTextSelection(0, 0)
					*seen = text
				}
				ui.Text(c, locales.Text("操作按当前名称执行；预检后发生的同名替换仍可能受到影响。"))
				ui.Checkbox(c, &x.acceptName, locales.Text("接受按当前名称执行及同名替换风险")).Disabled(x.guarding)
				theme.Field(c, locales.Text("输入原名称确认操作"), func() {
					ui.TextInput(c, &x.confirmation).Disabled(x.guarding).FillWidth().Label(locales.Text("输入原名称确认操作"))
				}).FillWidth()
				if truncated {
					ui.Checkbox(c, &x.reviewed, locales.Text("已复制并检查完整对象预览")).Disabled(x.guarding)
				}
				ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
					if ui.Button(c, locales.Text("复制完整对象预览")).Clicked() {
						c.WriteClipboard(nativeObjectPreviewText(x.preview))
					}
					if ui.Button(c, locales.Text("返回编辑")).Clicked() {
						s.CancelNativeObjectManagementGuard(d)
						x.showingPreview = false
						x.plan = nil
					}
					if ui.PrimaryButton(c, locales.Text("确认提交对象操作")).Disabled(!s.CanSubmitNativeObjectManagement(d)).Clicked() {
						s.SubmitNativeObjectManagement(d, c.Services())
					}
				})
			})
		})
		if !x.showingPreview {
			s.CancelNativeObjectManagementGuard(d)
			x.plan = nil
		}
	}
	if x.guard {
		theme.Modal(c, &x.guard, func() {
			width, _ := c.Size()
			ui.Column(c).Width(min(float32(600), width-40)).Gap(10).Children(func() {
				ui.Text(c, locales.Text("保留原对象草稿与证据？")).Bold()
				ui.Text(c, locales.Text("离开将放弃本地草稿与证据。已发送操作不会回滚，结果未知的原请求不能重放。"))
				ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
					if ui.Button(c, locales.Text("继续处理对象操作")).Clicked() {
						x.guard = false
						x.next = nil
					}
					if d.loading && ui.Button(c, locales.Text("停止管理等待")).Disabled(x.cancelRequested).Clicked() {
						s.CancelNativeObjectManagement(d)
					}
					if x.export != nil && ui.Button(c, locales.Text("取消导出")).Clicked() {
						s.CancelNativeObjectExport(d)
					}
					if ui.Button(c, locales.Text("放弃原对象草稿并离开")).Disabled(d.loading || x.export != nil).Clicked() {
						next := x.next
						s.abandonNativeObjects(d)
						x.guard = false
						x.next = nil
						if next != nil {
							next(c.Services())
						}
					}
				})
			})
		})
		if !x.guard {
			x.next = nil
		}
	}
}
