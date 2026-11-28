package shell

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
	"github.com/nyakang/nyadb/internal/ui/navigation"
	"github.com/nyakang/nyadb/locales"
)

func TestManticoreNativePublicShellGridWriteExportAndExplicitRecovery(t *testing.T) {
	f := manticorefixture.Read(t)
	ctx := context.Background()
	s, _, profiles, _ := profileTestState(t)
	dbruntime.RegisterBuiltins(s.runtime, nil)
	parsed, err := connections.ParseURI(f.URI())
	if err != nil {
		t.Fatal("fixture URI rejected")
	}
	p := parsed.Profile
	p.Name = "Public Manticore"
	p, err = profiles.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	sibling := p
	sibling.ID, sibling.Name = 0, "Sibling Manticore"
	sibling, err = profiles.Create(ctx, sibling)
	if err != nil {
		t.Fatal(err)
	}
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	if err = vault.Set(sibling.ID, "", f.Secret()); err != nil {
		t.Fatal(err)
	}
	s.loadProfiles()
	s.selectProfileByName(p.Name)
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	defer i18n.SetLocaleFunc(nil)
	s.SetConnectionWindowHost(func() {}, func() {})
	s.openConnectionDialog()
	chooser := ui.NewTester(s.ConnectionWindowView, 920, 780)
	if err = chooser.Click(locales.Text("搜索连接类型")); err != nil {
		t.Fatal(err)
	}
	chooser.Type("Manticore")
	chooser.Frame()
	if err = chooser.Click(locales.Text("选择 ") + "Manticore Search"); err != nil {
		t.Fatal(err)
	}
	f.Screenshot(t, chooser, "shell-public-chooser")
	if err = chooser.Click(locales.Text("下一步")); err != nil {
		t.Fatal(err)
	}
	if s.connectionEditor.Draft().Kind != connections.ManticoreSearch {
		t.Fatal("chooser lost independent product identity")
	}
	if err = chooser.Click(locales.Text("取消连接向导")); err != nil {
		t.Fatal(err)
	}
	var services ui.Services
	tt := ui.NewTester(func(c *ui.Context) { services = c.Services(); s.View(c) }, 1280, 800)
	wait := func(done func() bool) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for !done() && time.Now().Before(deadline) {
			tt.Frame()
			time.Sleep(3 * time.Millisecond)
		}
		tt.Frame()
		if !done() {
			t.Fatal("public workbench did not settle")
		}
	}
	click := func(label string) {
		t.Helper()
		tt.Frame()
		if err := tt.Click(locales.Text(label)); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	tt.Frame()
	if s.sqlNamespace(p.ID, "") != (contract.NamespaceRef{ProfileID: p.ID, Catalog: "Manticore"}) {
		t.Fatal("offline SQL namespace changed")
	}
	if f.Secret() != "" {
		taskPanelField(t, tt, "本次 Manticore Search 会话密码", f.Secret())
		if tt.HasText(f.Secret()) {
			t.Fatal("temporary credential displayed")
		}
	}
	if err = tt.RightClick(p.Name); err != nil {
		t.Fatal(err)
	}
	if err = tt.ChooseMenuItem(locales.Text("打开连接")); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
	if !s.runtime.IsConnected(p.ID) {
		t.Fatal("public session failed", s.sessions.Current().Error)
	}
	session, err := s.runtime.Session(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	inspect, err := session.(contract.QueryProvider).ReserveQuery(92001)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(inspect.Release)
	run := func(sql string) contract.SQLResult {
		t.Helper()
		r, e := inspect.Execute(ctx, "Manticore", sql)
		if e != nil {
			t.Fatal("original native SQL", e)
		}
		return r
	}
	table := fmt.Sprintf("nyadb_shell92_%d", time.Now().UnixNano())
	run("CREATE TABLE " + table + " (title text, qty integer)")
	run("INSERT INTO " + table + " (id,title,qty) VALUES (9223372036854775807,'original 猫',7)")
	s.openMySQLDatabase(services, "Manticore", true)
	wait(func() bool {
		return s.sessions.Current().Pending == "" && s.sessions.Current().Cache["Manticore"] != nil
	})
	s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: p.ID, Database: "Manticore", Object: table, Category: "表"})
	tab := s.currentTab()
	if tab == nil || tab.data == nil {
		t.Fatal("qualified shared data document missing")
	}
	d := tab.data
	wait(func() bool { return !d.Busy() })
	if d.Page() == nil || d.Error() != "" || d.Object() != (contract.ObjectRef{ProfileID: p.ID, Catalog: "Manticore", Kind: "table", Name: table}) || len(d.Page().Rows) != 1 || d.Page().Rows[0][0].Value.Text != "9223372036854775807" {
		t.Fatal("shared typed page", d.Error())
	}
	f.Screenshot(t, tt, "shell-shared-grid")
	click("添加记录")
	tt.Command("cancel")
	tt.Frame()
	s.dataWorkspace.EditCell(services, d, 1, "id", contract.Cell{Kind: contract.Integer, Text: "2"})
	s.dataWorkspace.EditCell(services, d, 1, "title", contract.Cell{Kind: contract.Text, Text: "inserted 猫"})
	s.dataWorkspace.EditCell(services, d, 1, "qty", contract.Cell{Kind: contract.Integer, Text: "8"})
	click("保存数据更改")
	wait(func() bool { return tt.HasText(locales.Text("确认 Manticore 数据写入")) || !d.Busy() })
	if !tt.HasText(locales.Text("确认 Manticore 数据写入")) {
		t.Fatal("original confirmation missing", d.Error())
	}
	f.Screenshot(t, tt, "shell-insert-preview")
	click("取消")
	if !d.HasDraft() || len(run("SELECT id FROM "+table).Rows) != 1 {
		t.Fatal("preview cancel wrote or discarded draft")
	}
	click("保存数据更改")
	wait(func() bool { return tt.HasText(locales.Text("确认 Manticore 数据写入")) || !d.Busy() })
	click("确认并提交更改")
	wait(func() bool { return !d.Busy() })
	if d.HasDraft() || d.Error() != "" || len(run("SELECT id FROM "+table).Rows) != 2 {
		t.Fatal("public insert acknowledgement", d.Error())
	}
	click("原生顺序写入回执")
	click("复制完整回执")
	receipt := tt.Clipboard()
	if !json.Valid([]byte(receipt)) {
		t.Fatal("complete original receipt missing")
	}
	f.Screenshot(t, tt, "shell-insert-receipt")
	click("关闭")
	var exported bytes.Buffer
	s.SetEngineFiles(func(name string) (string, error) { return name, nil }, func(_ string, write func(io.Writer) error) error { return write(&exported) })
	s.dataWorkspace.ExportJSONL(services, d)
	wait(func() bool { return !d.Busy() })
	if d.Error() != "" || bytes.Count(exported.Bytes(), []byte{'\n'}) != 2 {
		t.Fatal("public JSONL export", d.Error())
	}
	s.openMySQLStructure(services, "Manticore", table, true)
	structure := s.currentTab().object
	if structure == nil {
		t.Fatal("public structure document missing")
	}
	wait(func() bool { return !structure.DesignBusy() && !structure.Loading() })
	if structure.Error() != "" || structure.Object() != d.Object() {
		t.Fatal("original structure identity", structure.Error())
	}
	f.Screenshot(t, tt, "shell-native-structure")
	s.openQuery()
	q := s.currentTab().query
	wait(func() bool { return !q.Preparing() && !q.Loading() })
	q.Editor.Buffer.Set("SELECT id,qty FROM " + table)
	click("运行当前或选中 SQL")
	wait(func() bool { return !q.Loading() })
	if q.Result() == nil || q.Error() != "" {
		t.Fatal("public SQL", q.Error())
	}
	s.selectProfileByName(sibling.Name)
	s.sessions.Connect(sibling, services.Invalidate)
	wait(func() bool { return s.sessions.StatusFor(sibling.ID) != "连接中" })
	if !s.runtime.IsConnected(sibling.ID) {
		t.Fatal("sibling public session failed")
	}
	siblingGeneration := s.runtime.Generation(sibling.ID)
	s.selectProfileByName(p.Name)
	// Activation of the SQL tab is by its original identity, not the selected row.
	for i, candidate := range s.tabs {
		if candidate.query == q {
			s.activeTab = i
		}
	}
	source := "INSERT INTO " + table + " (id,qty) VALUES (999,99)"
	q.Editor.Buffer.Set(source)
	generation := s.runtime.Generation(p.ID)
	s.disconnectMySQLProfile(p.ID)
	tt.Frame()
	if !q.NeedsRecovery() || q.Editor.Buffer.String() != source || d.Page() != nil || !s.runtime.IsConnected(sibling.ID) || s.runtime.Generation(sibling.ID) != siblingGeneration {
		t.Fatal("disconnect lost original text or affected sibling")
	}
	f.Screenshot(t, tt, "shell-disconnected")
	if err = vault.Set(p.ID, "", f.Secret()); err != nil {
		t.Fatal(err)
	}
	s.sessions.Connect(p, services.Invalidate)
	wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
	if !s.runtime.IsConnected(p.ID) {
		t.Fatal("vault recovery failed", s.sessions.Current().Error)
	}
	click("建立新物理会话（不执行现有 SQL）")
	wait(func() bool { return !q.NeedsRecovery() && !q.Loading() && !q.Preparing() })
	if q.Result() != nil || q.Editor.Buffer.String() != source || s.runtime.Generation(p.ID) <= generation {
		t.Fatal("explicit recovery altered original SQL")
	}
	session, err = s.runtime.Session(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	inspect, err = session.(contract.QueryProvider).ReserveQuery(92002)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(inspect.Release)
	if len(run("SELECT id FROM "+table+" WHERE id=999").Rows) != 0 {
		t.Fatal("recovery replayed SQL")
	}
	for _, language := range []string{"zh-Hans", "en"} {
		i18n.SetLocaleFunc(func() string { return language })
		tt.SetLocale(language)
		f.Screenshot(t, tt, language+"-shell-recovered")
	}
	run("DROP TABLE " + table)
	f.Evidence(t, "public-shell.json", map[string]any{"test": t.Name(), "typed_grid": true, "insert_preview_canceled_without_write": true, "receipt": json.RawMessage(receipt), "export_rows": 2, "original_generation": generation, "replacement_generation": s.runtime.Generation(p.ID), "recovery_replayed": false, "temporary_credentials": f.Secret() != "", "vault_recovery": true, "sibling_generation": siblingGeneration, "sibling_unchanged": s.runtime.Generation(sibling.ID) == siblingGeneration})
}
