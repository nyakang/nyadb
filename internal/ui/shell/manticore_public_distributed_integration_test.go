package shell

import (
	"context"
	"encoding/json"
	"fmt"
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

func TestManticoreNativePublicDistributedShellNavigationAndRecovery(t *testing.T) {
	f := manticorefixture.Read(t)
	ctx := context.Background()
	s, _, profiles, _ := profileTestState(t)
	dbruntime.RegisterBuiltins(s.runtime, nil)
	p, err := profiles.Create(ctx, f.Profile(t, 0))
	if err != nil {
		t.Fatal(err)
	}
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	if err = vault.Set(p.ID, "", f.Secret()); err != nil {
		t.Fatal(err)
	}
	s.loadProfiles()
	control := dbruntime.New()
	dbruntime.RegisterBuiltins(control, nil)
	defer control.Close()
	cp := f.Profile(t, 9699)
	native, err := control.ConnectSession(ctx, cp, f.Secret())
	if err != nil {
		t.Fatal(err)
	}
	q, err := native.(contract.QueryProvider).ReserveQuery(9699)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	run := func(sql string) {
		t.Helper()
		if _, err := q.Execute(ctx, "Manticore", sql); err != nil {
			t.Fatal(err)
		}
	}
	name := fmt.Sprintf("nyadb_dist_shell96_%d", time.Now().UnixNano())
	table := name + "_dist"
	run("CREATE TABLE " + name + " (title text,qty integer)")
	defer run("DROP TABLE " + name)
	run("INSERT INTO " + name + " (id,title,qty) VALUES (1,'public distributed 猫',7)")
	run("CREATE TABLE " + table + " type='distributed' local='" + name + "' agent='127.0.0.1:9:absent' agent_connect_timeout='100' agent_query_timeout='100'")
	defer run("DROP TABLE " + table)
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
			f.Screenshot(t, tt, "distributed-shell-timeout")
			t.Fatal("public distributed workbench did not settle")
		}
	}
	tt.Frame()
	s.selectProfileByName(p.Name)
	s.sessions.Connect(p, services.Invalidate)
	wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
	if !s.runtime.IsConnected(p.ID) {
		t.Fatal("public connect failed")
	}
	open := func() {
		s.openMySQLDatabase(services, "Manticore", true)
		wait(func() bool {
			return s.sessions.Current().Pending == "" && s.sessions.Current().Cache["Manticore"] != nil
		})
		s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: p.ID, Database: "Manticore", Object: table, Category: "表"})
		wait(func() bool { return s.currentTab() != nil && s.currentTab().data != nil && !s.currentTab().data.Busy() })
	}
	open()
	d := s.currentTab().data
	if d.Error() != "" || d.Page() == nil || d.Page().ReadWarning == "" || d.Page().Editable == nil || *d.Page().Editable {
		t.Fatal("public distributed page", d.Error())
	}
	original := d.Page().NativeReadJSON
	for _, lang := range []string{"zh-Hans", "en"} {
		i18n.SetLocaleFunc(func() string { return lang })
		tt.SetLocale(lang)
		tt.Frame()
		f.Screenshot(t, tt, lang+"-public-distributed-shell")
		if err := tt.Click(locales.Text("原始读取回执")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(locales.Text("复制完整回执")); err != nil {
			t.Fatal(err)
		}
		if tt.Clipboard() != original {
			t.Fatal("public receipt changed")
		}
		if err := tt.Click(locales.Text("关闭")); err != nil {
			t.Fatal(err)
		}
	}
	s.openMySQLStructure(services, "Manticore", table, false)
	wait(func() bool {
		return s.currentTab() != nil && s.currentTab().object != nil && !s.currentTab().object.Loading()
	})
	if !tt.HasText(locales.Text("分布式来源")) {
		t.Fatal("public source view missing", tt.Texts())
	}
	f.Screenshot(t, tt, "public-distributed-shell-sources")
	generation := s.runtime.Generation(p.ID)
	s.sessions.Disconnect(p.ID)
	tt.Frame()
	s.sessions.Connect(p, services.Invalidate)
	wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
	open()
	if s.runtime.Generation(p.ID) <= generation || s.currentTab().data.Page().Rows[0][2].Text != "7" {
		t.Fatal("explicit recovery did not preserve real data")
	}
	var receipt any
	if json.Unmarshal([]byte(original), &receipt) != nil {
		t.Fatal("original receipt invalid")
	}
	f.Evidence(t, "public-distributed-shell.json", map[string]any{"original": receipt, "generation": generation, "replacement_generation": s.runtime.Generation(p.ID), "public_navigation": true, "explicit_recovery": true})
}
