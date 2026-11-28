package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
	"github.com/nyakang/nyadb/internal/ui/navigation"
	"github.com/nyakang/nyadb/locales"
)

func TestManticoreNativePublicModeShellConfirmationParkingExportAndRecovery(t *testing.T) {
	f := manticorefixture.Read(t)
	plain := os.Getenv("NYADB_MANTICORE_PLAIN_IT") == "1"
	ctx := context.Background()
	s, _, profiles, _ := profileTestState(t)
	dbruntime.RegisterBuiltins(s.runtime, nil)
	gate := manticorefixture.NewPacketGate(t, f.Endpoint)
	p := f.Profile(t, 0)
	p.Name = "Original public mode"
	host, port, err := net.SplitHostPort(gate.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	p.Host, p.Port = host, uint16(n)
	p, err = profiles.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	sibling := f.Profile(t, 0)
	sibling.Name = "Sibling public mode"
	sibling, err = profiles.Create(ctx, sibling)
	if err != nil {
		t.Fatal(err)
	}
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	if err = vault.Set(p.ID, "", f.Secret()); err != nil {
		t.Fatal(err)
	}
	if err = vault.Set(sibling.ID, "", f.Secret()); err != nil {
		t.Fatal(err)
	}
	s.loadProfiles()
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	defer i18n.SetLocaleFunc(nil)
	var services ui.Services
	tt := ui.NewTester(func(c *ui.Context) { services = c.Services(); s.View(c) }, 1280, 800)
	wait := func(done func() bool) {
		t.Helper()
		until := time.Now().Add(30 * time.Second)
		for !done() && time.Now().Before(until) {
			tt.Frame()
			time.Sleep(3 * time.Millisecond)
		}
		tt.Frame()
		if !done() {
			f.Screenshot(t, tt, "public-mode-timeout")
			t.Fatal("public mode workbench did not settle")
		}
	}
	click := func(label string) {
		t.Helper()
		tt.Frame()
		if err := tt.Click(locales.Text(label)); err != nil {
			f.Screenshot(t, tt, "public-mode-click-failure")
			t.Fatal(label, err, tt.Texts())
		}
		tt.Frame()
	}
	tt.Frame()
	s.selectProfileByName(sibling.Name)
	s.sessions.Connect(sibling, services.Invalidate)
	wait(func() bool { return s.sessions.StatusFor(sibling.ID) != "连接中" })
	control, err := s.runtime.Session(sibling.ID)
	if err != nil {
		t.Fatal(err)
	}
	q, err := control.(contract.QueryProvider).ReserveQuery(9404)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	run := func(sql string) contract.SQLResult {
		t.Helper()
		out, e := q.Execute(ctx, "Manticore", sql)
		if e != nil {
			t.Fatal(sql, e)
		}
		return out
	}
	table, mode := "nyadb_plain", "local"
	long := " " + strings.Repeat("猫", 2049)
	if !plain {
		table, mode = fmt.Sprintf("nyadb_shell_mode94_%d", time.Now().UnixNano()), "percolate"
		long = " " + strings.Repeat("猫🙂", 1025)
		run("CREATE TABLE " + table + " (title text,tag string) type='pq'")
		defer run("DROP TABLE " + table)
		run("INSERT INTO " + table + " (id,query,tags,filters) VALUES (1,'hello','" + long + "','tag=\\'a\\'')")
	} else {
		defer run("UPDATE nyadb_plain SET qty=2 WHERE id=2")
	}
	s.selectProfileByName(p.Name)
	for i := 0; i < 2; i++ {
		if i > 0 {
			s.sessions.Disconnect(p.ID)
		}
		s.sessions.Connect(p, services.Invalidate)
		wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
		if !s.runtime.IsConnected(p.ID) {
			t.Fatal("public mode session failed")
		}
	}
	generation := s.runtime.Generation(p.ID)
	s.openMySQLDatabase(services, "Manticore", true)
	wait(func() bool {
		return s.sessions.Current().Pending == "" && s.sessions.Current().Cache["Manticore"] != nil
	})
	s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: p.ID, Database: "Manticore", Object: table, Category: "表"})
	originalTab := s.currentTab()
	if originalTab == nil || originalTab.data == nil {
		t.Fatal("public mode data document missing")
	}
	d := originalTab.data
	wait(func() bool { return !d.Busy() })
	want := []string{"insert", "delete", "replace"}
	if plain {
		want = []string{"update"}
	}
	if d.Page() == nil || d.Error() != "" || !slices.Equal(d.Page().EditKinds, want) || d.Object().Kind != "table" || d.Object().ProfileID != p.ID {
		t.Fatal("public mode permissions/identity", d.Error())
	}
	f.Screenshot(t, tt, "public-mode-grid")
	confirmation := "确认 Manticore 数据写入"
	if plain {
		s.dataWorkspace.EditCell(services, d, 1, "qty", contract.Cell{Kind: contract.Integer, Text: "27"})
	} else {
		s.dataWorkspace.ReplaceRecord(services, d, 0)
		wait(func() bool { return !d.Busy() })
		if !d.HasDraft() {
			t.Fatal("complete replacement source missing")
		}
		s.dataWorkspace.EditCell(services, d, 0, "query", contract.Cell{Kind: contract.Text, Text: "@title world"})
		confirmation = "确认 Manticore 存储查询替换"
	}
	click("保存数据更改")
	wait(func() bool { return tt.HasText(locales.Text(confirmation)) || !d.Busy() })
	if !tt.HasText(locales.Text(confirmation)) {
		t.Fatal("mode-specific native confirmation missing", d.Error())
	}
	f.Screenshot(t, tt, "public-mode-confirmation")
	click("取消")
	if !d.HasDraft() {
		t.Fatal("cancel discarded original mode draft")
	}
	if plain {
		if actual := run("SELECT qty FROM nyadb_plain WHERE id=2"); actual.Rows[0][0] != "2" {
			t.Fatal("canceled preview wrote", actual)
		}
	} else {
		if actual := run("SELECT query FROM " + table + " WHERE id=1"); actual.Rows[0][0] != "hello" {
			t.Fatal("canceled replacement wrote", actual)
		}
	}
	click("保存数据更改")
	wait(func() bool { return tt.HasText(locales.Text(confirmation)) || !d.Busy() })
	click("复制完整预览")
	var preview struct{ Statements []struct{ SQL string } }
	if err = json.Unmarshal([]byte(tt.Clipboard()), &preview); err != nil || len(preview.Statements) != 1 {
		t.Fatal("complete native preview unavailable", err)
	}
	observed := gate.Arm(preview.Statements[0].SQL, "hold")
	click("确认并提交更改")
	select {
	case packet := <-observed:
		if len(packet) < 5 || packet[4] != 0 {
			t.Fatal("actual mode write OK absent")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("actual original mode write not observed")
	}
	if !d.Busy() || !d.HasDraft() {
		t.Fatal("held receipt published early")
	}
	s.selectProfileByName(sibling.Name)
	gate.Resume()
	for until := time.Now().Add(200 * time.Millisecond); time.Now().Before(until); {
		tt.Frame()
		if !d.Busy() || !d.HasDraft() {
			t.Fatal("foreign profile consumed mode receipt")
		}
		time.Sleep(time.Millisecond)
	}
	s.selectProfileByName(p.Name)
	for i, candidate := range s.tabs {
		if candidate == originalTab {
			s.activeTab = i
		}
	}
	wait(func() bool { return !d.Busy() })
	if d.HasDraft() || d.Error() != "" || gate.Calls() != 1 {
		t.Fatal("original mode receipt not delivered once", d.Error())
	}
	var actual contract.SQLResult
	if !plain {
		actual = run("SELECT id,query,tags,filters FROM " + table + " WHERE id=1")
	}
	if plain {
		actual = run("SELECT qty FROM nyadb_plain WHERE id=2")
		if actual.Rows[0][0] != "27" {
			t.Fatal(actual)
		}
	} else if len(actual.Rows) != 1 || actual.Rows[0][1] != "@title world" || actual.Rows[0][2] != long || actual.Rows[0][3] != "tag='a'" {
		t.Fatal("replacement lost complete original values", actual)
	}
	click("原生顺序写入回执")
	click("复制完整回执")
	receipt := tt.Clipboard()
	if !json.Valid([]byte(receipt)) {
		t.Fatal("complete mode receipt unavailable")
	}
	f.Screenshot(t, tt, "public-mode-parked-receipt")
	click("关闭")
	var exported bytes.Buffer
	s.SetEngineFiles(func(name string) (string, error) { return name, nil }, func(_ string, write func(io.Writer) error) error { return write(&exported) })
	s.dataWorkspace.ExportJSONL(services, d)
	wait(func() bool { return !d.Busy() })
	rows := 1
	if plain {
		rows = 2008
	}
	if d.Error() != "" || bytes.Count(exported.Bytes(), []byte{'\n'}) != rows || !strings.Contains(exported.String(), long) {
		t.Fatal("public complete mode export", d.Error())
	}
	s.disconnectMySQLProfile(p.ID)
	tt.Frame()
	if d.Page() != nil || !s.runtime.IsConnected(sibling.ID) || s.runtime.Generation(sibling.ID) != control.Generation() {
		t.Fatal("mode disconnect did not preserve sibling/dispose original")
	}
	s.sessions.Connect(p, services.Invalidate)
	wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
	s.openMySQLDatabase(services, "Manticore", true)
	wait(func() bool {
		return s.sessions.Current().Pending == "" && s.sessions.Current().Cache["Manticore"] != nil
	})
	s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: p.ID, Database: "Manticore", Object: table, Category: "表"})
	fresh := s.currentTab().data
	if fresh == nil || fresh == d {
		t.Fatal("explicit fresh original document missing")
	}
	wait(func() bool { return !fresh.Busy() })
	if fresh.Page() == nil || fresh.Error() != "" || fresh.Object() != d.Object() || !slices.Equal(fresh.Page().EditKinds, want) || gate.Calls() != 1 || s.runtime.Generation(p.ID) <= generation {
		t.Fatal("public mode recovery lost original mode or replayed", fresh.Error())
	}
	for _, lang := range []string{"zh-Hans", "en"} {
		i18n.SetLocaleFunc(func() string { return lang })
		tt.SetLocale(lang)
		f.Screenshot(t, tt, lang+"-public-mode-recovery")
	}
	f.Evidence(t, "public-mode-shell.json", map[string]any{"mode": mode, "generation": generation, "replacement_generation": s.runtime.Generation(p.ID), "sibling_generation": control.Generation(), "page": fresh.Page(), "original": json.RawMessage(receipt), "actual": actual, "export_rows": rows, "native_dispatches": gate.Calls(), "confirmation_canceled_without_write": true, "parked_original_receipt": true, "explicit_recovery_without_replay": true})
}
