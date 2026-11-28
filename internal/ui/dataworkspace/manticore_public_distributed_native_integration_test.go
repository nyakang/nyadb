package dataworkspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestManticoreNativePublicDistributedGridReceiptParkingAndCount(t *testing.T) {
	f := manticorefixture.Read(t)
	ctx := context.Background()
	m := dbruntime.New()
	dbruntime.RegisterBuiltins(m, nil)
	defer m.Close()
	p := f.Profile(t, 9604)
	native, err := m.ConnectSession(ctx, p, f.Secret())
	if err != nil {
		t.Fatal(err)
	}
	q, err := native.(contract.QueryProvider).ReserveQuery(9604)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	run := func(sql string) {
		t.Helper()
		if _, err := q.Execute(ctx, "Manticore", sql); err != nil {
			t.Fatal(sql, err)
		}
	}
	name := fmt.Sprintf("nyadb_dist_grid96_%d", time.Now().UnixNano())
	table := name + "_dist"
	run("CREATE TABLE " + name + " (title text,qty integer)")
	defer run("DROP TABLE " + name)
	run("INSERT INTO " + name + " (id,title,qty) VALUES (1,'original distributed 猫',7)")
	run("CREATE TABLE " + table + " type='distributed' local='" + name + "' agent='127.0.0.1:9:absent' agent_connect_timeout='100' agent_query_timeout='100'")
	defer run("DROP TABLE " + table)
	active := Session{ProfileID: p.ID, Generation: native.Generation(), Connected: true}
	s := New(Dependencies{Session: func() Session { return active }, SessionFor: func(id int64) Session {
		return Session{ProfileID: id, Generation: m.Generation(id), Connected: m.IsConnected(id)}
	}, RuntimeFor: func(id int64) Runtime {
		session, e := m.Session(id)
		if e != nil {
			return Runtime{}
		}
		return contract.ComposeData(session)
	}, Inspector: InspectorDependencies{Session: func() Session { return active }, Profile: func(id int64) (connections.Profile, bool) { return p, id == p.ID }}})
	defer s.CloseAll()
	d := s.OpenObject(9604, m.Namespace(p.ID, "Manticore").Object("table", table), contract.ComposeData(native).Capabilities)
	if d == nil || d.runtimeLease == nil {
		t.Fatal("original distributed document unavailable")
	}
	wait := func(done func() bool) {
		t.Helper()
		until := time.Now().Add(20 * time.Second)
		for !done() && time.Now().Before(until) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if !done() {
			t.Fatal("distributed UI did not settle")
		}
	}
	s.Load(ui.Services{}, d, false)
	active.ProfileID = 9999
	until := time.Now().Add(15 * time.Second)
	for len(d.results) == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	s.Consume(ui.Services{})
	if !d.loading || d.page != nil {
		t.Fatal("foreign profile consumed original page")
	}
	active.ProfileID = p.ID
	wait(func() bool { return !d.loading })
	if d.err != "" || d.page == nil || d.page.ReadWarning == "" || d.editable() || len(d.page.RowRefs) != 0 {
		t.Fatal(d.err)
	}
	panel := s.inspectorPanel(d)
	s.inspector.LoadInfo(panel, nil, false)
	s.inspector.LoadCount(panel, nil)
	wait(func() bool { return !panel.InfoLoading() && !panel.CountLoading() })
	if panel.Count() == nil || *panel.Count() != 1 || panel.info.countObservation == nil || panel.info.countObservation.Warning == "" || panel.info.countObservation.Label == "" {
		t.Fatal("count semantics lost", panel.CountError())
	}
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	defer i18n.SetLocaleFunc(nil)
	tt := ui.NewTester(func(c *ui.Context) {
		theme.Apply(c)
		s.Consume(c.Services())
		ui.Row(c).Fill().Children(func() {
			ui.Box(c).Grow(1).MinWidth(0).FillHeight().Children(func() { s.View(c, d) })
			ui.Box(c).Width(330).FillHeight().Children(func() { s.InspectorView(c, d) })
		})
		s.Modals(c)
	}, 1280, 800)
	original := d.page.NativeReadJSON
	for _, lang := range []string{"zh-Hans", "en"} {
		i18n.SetLocaleFunc(func() string { return lang })
		tt.SetLocale(lang)
		tt.Frame()
		if !tt.HasText(locales.Text("服务器返回警告；结果可能不完整，请查看原始读取回执。")) || !tt.HasText(locales.Text("源匹配数（可能包含重复 ID）")) {
			t.Fatal(tt.Texts())
		}
		f.Screenshot(t, tt, lang+"-distributed-grid-count")
		if err := tt.Click(locales.Text("复制完整计数回执")); err != nil {
			t.Fatal(err)
		}
		if tt.Clipboard() != panel.info.countObservation.NativeJSON {
			t.Fatal("original count receipt changed")
		}
		if err := tt.Click(locales.Text("原始读取回执")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		f.Screenshot(t, tt, lang+"-distributed-read-receipt")
		if err := tt.Click(locales.Text("复制完整回执")); err != nil {
			t.Fatal(err)
		}
		if tt.Clipboard() != original {
			t.Fatal("read receipt changed")
		}
		if err := tt.Click(locales.Text("关闭")); err != nil {
			t.Fatal(err)
		}
	}
	exportPath := filepath.Join(t.TempDir(), "read.json")
	s.exportDataNativeEvidence(ui.Services{}, d, &d.nativeReadReceipt, func(mygo.SaveDialogOptions) (string, error) { return exportPath, nil }, "导出完整回执", "read.json")
	wait(func() bool { return d.nativeReadReceipt.Results == nil })
	raw, err := os.ReadFile(exportPath)
	if err != nil || string(raw) != original {
		t.Fatal(err)
	}
	// A new source declaration is explicit. The next live page can be clean;
	// its captured predecessor remains available in the original receipt dialog.
	run("DROP TABLE " + table)
	run("CREATE TABLE " + table + " type='distributed' local='" + name + "'")
	s.Load(ui.Services{}, d, true)
	wait(func() bool { return !d.loading })
	if d.err != "" || d.page.ReadWarning != "" || d.page.NativeReadJSON == original || d.nativeReadReceipt.JSON != original {
		t.Fatal("clean page repaired original diagnostic", d.err)
	}
	f.Evidence(t, "public-distributed-ui.json", map[string]any{"original": original, "clean": d.page, "count": panel.info.countObservation, "parked_original_page": true, "copied_exported_original": true})
	s.Close(d)
	if d.nativeReadReceipt.JSON != "" || d.runtimeLease != nil {
		t.Fatal("close retained original receipt/lease")
	}
}
