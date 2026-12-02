package dataworkspace

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/influxdb"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestInfluxDBNativeDeleteSharedGridOriginalReceipts(t *testing.T) {
	if os.Getenv("NYADB_INFLUXDB_IT") != "1" {
		t.Skip("owned native fixture required")
	}
	var fixture struct {
		Fault struct {
			Config                 connections.InfluxDBConfig
			Name, Secret, Database string
		}
		Evidence string
	}
	raw, e := os.ReadFile(os.Getenv("NYADB_INFLUXDB_FIXTURE"))
	if e != nil || json.Unmarshal(raw, &fixture) != nil || fixture.Evidence == "" {
		t.Fatal("invalid native fixture")
	}
	cfg := fixture.Fault
	defer i18n.SetLocaleFunc(nil)
	for _, mode := range []string{"success", "loss", "cancel", "partial", "postloss", "generation"} {
		t.Run(mode, func(t *testing.T) {
			name := "delete157_grid_" + mode
			lines := fmt.Sprintf("%s,host=a value=1i 1700000000000000001\n%s,host=b value=2i 1700000000000000002\n%s,host=c value=3i 1700000000000000003\n", name, name, name)
			req, e := http.NewRequest("POST", cfg.Config.Endpoint+cfg.Config.APIPath+"/write?db="+url.QueryEscape(cfg.Database)+"&precision=ns", strings.NewReader(lines))
			if e != nil {
				t.Fatal(e)
			}
			req.SetBasicAuth(cfg.Config.Username, cfg.Secret)
			client := &http.Client{Timeout: 10 * time.Second}
			response, e := client.Do(req)
			if e != nil {
				t.Fatal(e)
			}
			response.Body.Close()
			if response.StatusCode != 204 {
				t.Fatal("owned fixture setup", response.StatusCode)
			}
			handle, e := influxdb.OpenScopedSession(context.Background(), 1572, cfg.Config, cfg.Secret, influxdb.InfluxQL)
			if e != nil {
				t.Fatal(e)
			}
			defer handle.Close()
			active := Session{ProfileID: 1572, Generation: 1, Connected: true}
			activities := make(chan contract.ActivityResult, 2)
			s := New(Dependencies{NamespaceLabel: func(contract.NamespaceRef) string { return "Original database" }, Session: func() Session { return active }, SessionFor: func(id int64) Session { return Session{ProfileID: id, Generation: active.Generation, Connected: true} }, RuntimeFor: func(int64) Runtime { return contract.ComposeData(handle) }, RecordActivity: func(r contract.ActivityRequest) func(contract.ActivityResult) {
				if r.Source != "data_write" {
					return nil
				}
				return func(r contract.ActivityResult) { activities <- r }
			}, Inspector: InspectorDependencies{Session: func() Session { return active }, Profile: func(id int64) (connections.Profile, bool) {
				return connections.Profile{ID: id, Kind: connections.Kind("influxdb"), Name: "Original InfluxDB"}, true
			}}})
			defer s.CloseAll()
			d := s.OpenObject(15720, handle.Namespace(cfg.Database).Object("table", name), handle.Capabilities())
			d.limit = 100
			d.edit.Batch = true
			wait := func(predicate func() bool) {
				t.Helper()
				deadline := time.Now().Add(25 * time.Second)
				for !predicate() && time.Now().Before(deadline) {
					s.Consume(ui.Services{})
					time.Sleep(time.Millisecond)
				}
				if !predicate() {
					t.Fatal("native grid did not settle", d.err, d.edit.Err)
				}
			}
			s.Load(ui.Services{}, d, false)
			wait(func() bool { return !d.Busy() })
			if d.err != "" || len(d.page.Rows) != 3 || !d.editable() {
				t.Fatal("native delete grid", d.err)
			}
			d.selection.Add(0)
			d.selection.Add(1)
			d.selectedRow = 0
			consumeFrames := true
			tester := ui.NewTester(func(c *ui.Context) {
				theme.Apply(c)
				if consumeFrames {
					s.Consume(c.Services())
				}
				s.View(c, d)
				s.Modals(c)
			}, 1280, 800)
			click := func(label string) {
				t.Helper()
				tester.Frame()
				if e := tester.Click(locales.Text(label)); e != nil {
					t.Fatal(label, e)
				}
			}
			click("删除记录")
			if !d.HasDraft() || len(d.edit.Drafts) != 2 {
				t.Fatal("actual delete button did not stage originals")
			}
			click("保存数据更改")
			wait(func() bool { return d.mutation.open || !d.Busy() })
			if !d.mutation.open || d.mutation.plan == nil {
				t.Fatal("native preview unavailable", d.edit.Err)
			}
			originalPreview := d.mutation.snapshot.NativeJSON
			click("复制完整预览")
			if tester.Clipboard() != originalPreview {
				t.Fatal("preview clipboard lost original")
			}
			capture := func(stage string) {
				t.Helper()
				for _, lang := range []string{"en", "zh-Hans"} {
					i18n.SetLocaleFunc(func() string { return lang })
					for _, size := range [][2]int{{1280, 800}, {720, 520}} {
						tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, d); s.Modals(c) }, size[0], size[1])
						tt.Frame()
						f, e := os.Create(filepath.Join(fixture.Evidence, fmt.Sprintf("delete157-%s-%s-%s-%d.png", mode, stage, lang, size[0])))
						if e != nil {
							t.Fatal(e)
						}
						e = png.Encode(f, tt.Image())
						f.Close()
						if e != nil {
							t.Fatal(e)
						}
					}
				}
				i18n.SetLocaleFunc(nil)
			}
			if mode == "success" {
				capture("confirmation")
			}
			click("取消")
			if d.mutation.open || !d.HasDraft() || d.mutation.plan != nil {
				t.Fatal("cancel submitted or discarded original drafts")
			}
			click("保存数据更改")
			wait(func() bool { return d.mutation.open || !d.Busy() })
			if !d.mutation.open {
				t.Fatal("second explicit preview unavailable", d.edit.Err)
			}
			consumeFrames = false
			click("确认并提交更改")
			if !d.edit.Busy {
				t.Fatal("original executor not awaited")
			}
			if mode == "cancel" {
				marker := filepath.Join(fixture.Evidence, "forward-delete-grid_cancel.json")
				until := time.Now().Add(15 * time.Second)
				for {
					if _, e := os.Stat(marker); e == nil {
						break
					}
					if time.Now().After(until) {
						t.Fatal("native delete not forwarded")
					}
					time.Sleep(time.Millisecond)
				}
				click("停止数据操作")
				if !d.edit.Busy {
					t.Fatal("cancellation cleared work before acknowledgement")
				}
			}
			active.ProfileID = 999
			until := time.Now().Add(20 * time.Second)
			for len(d.edit.Results) == 0 && time.Now().Before(until) {
				time.Sleep(time.Millisecond)
			}
			s.Consume(ui.Services{})
			if !d.edit.Busy || d.nativeReceipt.JSON != "" || !d.HasDraft() {
				t.Fatal("parked completion changed a different active profile")
			}
			if mode == "generation" {
				active.Generation++
			}
			active.ProfileID = 1572
			wait(func() bool { return !d.Busy() })
			receipt := d.nativeReceipt.JSON
			if receipt == "" {
				t.Fatal("original complete receipt missing", d.edit.Err)
			}
			if mode == "success" {
				if d.HasDraft() || d.edit.Uncertain != nil || d.edit.Err != "" || len(d.page.Rows) != 1 {
					t.Fatal("verified deletion not applied", d.edit.Err)
				}
				i18n.SetLocaleFunc(func() string { return "en" })
				seen := 0
				for _, h := range d.tools.history {
					if h.Kind == "DELETE" {
						seen++
						if !h.RowsUnknown || !strings.Contains(mysqlDataHistoryLabel(h, 0), "The server did not report affected rows") {
							t.Fatal("history invented native count")
						}
					}
				}
				i18n.SetLocaleFunc(nil)
				if seen != 2 {
					t.Fatal("statement history missing")
				}
			} else {
				if !d.HasDraft() || d.edit.Uncertain == nil || s.CanSave(d) {
					t.Fatal("partial/stale/unknown batch unlocked", d.edit.Err)
				}
				s.Save(ui.Services{}, d)
				s.Cancel(d)
				s.Refresh(ui.Services{}, d)
				s.Consume(ui.Services{})
				if d.nativeReceipt.JSON != receipt || !d.HasDraft() || d.edit.Busy {
					t.Fatal("recovery replayed or replaced original receipt")
				}
			}
			activity := <-activities
			if (mode == "success" || mode == "partial" || mode == "postloss" || mode == "generation") && activity.AffectedRows != -1 {
				t.Fatal("activity invented exact native affected count", activity)
			}
			d.nativeReceipt.Open = true
			if mode == "success" || mode == "loss" || mode == "partial" {
				capture("receipt")
			}
			click("复制完整回执")
			if tester.Clipboard() != receipt {
				t.Fatal("receipt clipboard changed original bytes")
			}
			d.nativeReceipt.Open = false
			path := filepath.Join(fixture.Evidence, "delete157-grid-"+mode+"-receipt.json")
			s.exportNativeWriteReceipt(ui.Services{}, d, func(mygo.SaveDialogOptions) (string, error) { return path, nil })
			wait(func() bool { return d.nativeReceipt.Results == nil })
			raw, e = os.ReadFile(path)
			if e != nil || string(raw) != receipt {
				t.Fatal("receipt export changed original", e)
			}
			body, e := json.MarshalIndent(map[string]any{"receipt": json.RawMessage(receipt), "activity": activity, "draft_retained": d.HasDraft(), "locked": d.edit.Uncertain != nil, "page": d.page, "preview_canceled": true, "parked_original": true}, "", "  ")
			if e != nil {
				t.Fatal(e)
			}
			if os.WriteFile(filepath.Join(fixture.Evidence, "delete157-grid-"+mode+".json"), body, 0600) != nil {
				t.Fatal("cannot retain native evidence")
			}
		})
	}
}
