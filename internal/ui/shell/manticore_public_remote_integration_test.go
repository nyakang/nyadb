package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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

func TestManticoreNativePublicRemoteShellExportAndRecovery(t *testing.T) {
	f := manticorefixture.ReadLifecycle(t)
	ctx := context.Background()
	s, _, profiles, _ := profileTestState(t)
	dbruntime.RegisterBuiltins(s.runtime, nil)
	p, e := profiles.Create(ctx, f.Profile(t, 0))
	if e != nil {
		t.Fatal(e)
	}
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	if e = vault.Set(p.ID, "", f.Secret()); e != nil {
		t.Fatal(e)
	}
	s.loadProfiles()
	control := dbruntime.New()
	dbruntime.RegisterBuiltins(control, nil)
	defer control.Close()
	remote, e := control.ConnectSession(ctx, f.Remote().Profile(t, 9832), f.Secret())
	if e != nil {
		t.Fatal(e)
	}
	rq, e := remote.(contract.QueryProvider).ReserveQuery(9832)
	if e != nil {
		t.Fatal(e)
	}
	defer rq.Release()
	local, e := control.ConnectSession(ctx, f.Profile(t, 9833), f.Secret())
	if e != nil {
		t.Fatal(e)
	}
	q, e := local.(contract.QueryProvider).ReserveQuery(9833)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Release()
	run := func(q contract.QueryLease, sql string) {
		t.Helper()
		if _, e := q.Execute(ctx, "Manticore", sql); e != nil {
			t.Fatal(sql, e)
		}
	}
	name := fmt.Sprintf("nyadb_remote_shell98_%d", time.Now().UnixNano())
	table := name + "_dist"
	run(q, "CREATE TABLE "+name+" (title text,qty integer)")
	run(q, "INSERT INTO "+name+" (id,title,qty) VALUES (1,'local 猫',7)")
	run(rq, "CREATE TABLE "+name+" (title text,qty integer)")
	run(rq, "INSERT INTO "+name+" (id,title,qty) VALUES (2,'remote 猫',8)")
	run(q, "CREATE TABLE "+table+" type='distributed' local='"+name+"' agent='"+f.Agent()+":"+name+"' agent_connect_timeout='100' agent_query_timeout='100'")
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	defer i18n.SetLocaleFunc(nil)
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
			f.Screenshot(t, tt, "remote-shell-timeout")
			t.Fatal("public remote shell did not settle")
		}
	}
	click := func(label string) {
		t.Helper()
		if e := tt.Click(locales.Text(label)); e != nil {
			t.Fatal(label, e, tt.Texts())
		}
		tt.Frame()
	}
	tt.Frame()
	s.selectProfileByName(p.Name)
	s.sessions.Connect(p, services.Invalidate)
	wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
	if !s.runtime.IsConnected(p.ID) {
		t.Fatal("public connection failed")
	}
	s.openMySQLDatabase(services, "Manticore", true)
	wait(func() bool {
		return s.sessions.Current().Pending == "" && s.sessions.Current().Cache["Manticore"] != nil
	})
	s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: p.ID, Database: "Manticore", Object: table, Category: "表"})
	wait(func() bool { return s.currentTab() != nil && s.currentTab().data != nil && !s.currentTab().data.Busy() })
	d := s.currentTab().data
	generation := s.runtime.Generation(p.ID)
	if d.Error() != "" || d.Page() == nil || len(d.Page().Rows) != 2 || d.Page().ReadWarning != "" {
		t.Fatal("healthy public remote page", d.Error())
	}
	destination := filepath.Join(t.TempDir(), "original.csv")
	before := []byte("original destination\n")
	if e = os.WriteFile(destination, before, 0600); e != nil {
		t.Fatal(e)
	}
	prepare := func() {
		s.dataWorkspace.RequestAction(services, d, "export")
		tt.Frame()
		click("下一步")
		click("当前页")
		click("完整筛选结果")
		click("下一步")
		click("下一步")
		setTestInput(t, tt, locales.Text("目标文件路径"), destination)
	}
	prepare()
	if _, e = f.RemoteAction(ctx, "stop"); e != nil {
		t.Fatal(e)
	}
	click("导出")
	wait(func() bool { return !d.Busy() })
	if _, e = f.RemoteAction(ctx, "start"); e != nil {
		t.Fatal(e)
	}
	if tt.HasText(locales.Text("导出完成")) || !tt.HasText(locales.Text("服务器未返回完整导出数据；请查看原始导出失败回执。")) {
		t.Fatal("public incomplete export reported success", tt.Texts())
	}
	actual, e := os.ReadFile(destination)
	if e != nil || string(actual) != string(before) {
		t.Fatal("public failure replaced existing file", e)
	}
	click("复制完整导出失败回执")
	original := tt.Clipboard()
	var receipt struct {
		Reason   string
		Complete bool
		Object   contract.ObjectRef
	}
	if json.Unmarshal([]byte(original), &receipt) != nil || receipt.Reason != "incomplete" || receipt.Complete || receipt.Object.ProfileID != p.ID {
		t.Fatal(original)
	}
	for _, lang := range []string{"zh-Hans", "en"} {
		i18n.SetLocaleFunc(func() string { return lang })
		tt.SetLocale(lang)
		tt.Frame()
		f.Screenshot(t, tt, lang+"-remote-shell-export-failure")
	}
	click("关闭")
	s.dataWorkspace.Refresh(services, d)
	wait(func() bool { return !d.Busy() })
	if d.Error() != "" || d.Page().ReadWarning != "" || len(d.Page().Rows) != 2 || s.runtime.Generation(p.ID) != generation {
		t.Fatal("explicit public remote recovery failed", d.Error())
	}
	prepare()
	click("导出")
	wait(func() bool { return !d.Busy() })
	if !tt.HasText(locales.Text("导出完成")) {
		t.Fatal(tt.Texts())
	}
	f.Screenshot(t, tt, "en-remote-shell-export-success")
	click("关闭")
	actual, e = os.ReadFile(destination)
	if e != nil || !strings.Contains(string(actual), "remote 猫") || !strings.Contains(string(actual), "local 猫") {
		t.Fatal("new public export incomplete", e)
	}
	click("原始导出失败回执")
	click("复制完整回执")
	if tt.Clipboard() != original {
		t.Fatal("public recovery changed old failure")
	}
	f.Screenshot(t, tt, "en-remote-shell-retained-failure")
	click("关闭")
	f.Evidence(t, "public-remote-shell.json", map[string]any{"original_failure": json.RawMessage(original), "original_file_preserved": true, "public_navigation": true, "explicit_export_recovery": true, "original_generation": generation, "recovered_generation": s.runtime.Generation(p.ID)})
}
