package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
	"github.com/nyakang/nyadb/internal/ui/connectioneditor"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestManticoreNativePublicEditorVaultCheckRestartAndRollback(t *testing.T) {
	f := manticorefixture.Read(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "config.sqlite")
	db, err := localdb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	profiles := connections.NewService(localdb.NewProfileStore(db))
	vault := &zooPublicVault{secrets: map[string]string{}}
	m := dbruntime.New()
	dbruntime.RegisterBuiltins(m, nil)
	t.Cleanup(func() { m.Close() })
	checks, successes, failures := 0, 0, 0
	s := connectioneditor.New(connectioneditor.Dependencies{Profiles: profiles, Vault: vault, TestConnection: func(ctx context.Context, p connections.Profile, secret string) error {
		err := m.Test(ctx, p, secret)
		return err
	}})
	t.Cleanup(s.Close)
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	defer i18n.SetLocaleFunc(nil)
	if err = s.ImportURI(f.URI()); err != nil {
		t.Fatal("original URI rejected")
	}
	width, height := float32(920), float32(780)
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, width, height) }, 920, 780)
	click := func(label string) {
		t.Helper()
		tt.Frame()
		if err := tt.Click(locales.Text(label)); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	input := func(label, value string) {
		t.Helper()
		click(label)
		tt.Command("selectAll")
		tt.Type(value)
		tt.Frame()
	}
	check := func(wantOK bool) {
		t.Helper()
		click("测试连接")
		deadline := time.Now().Add(30 * time.Second)
		for s.Testing() && time.Now().Before(deadline) {
			tt.Frame()
			time.Sleep(3 * time.Millisecond)
		}
		tt.Frame()
		if s.Testing() || (s.Error() == "") != wantOK {
			t.Fatal("real connection check mismatch", s.Error())
		}
		checks++
		if wantOK {
			successes++
		} else {
			failures++
		}
	}
	input("连接名称", "Public Manticore editor")
	check(true)
	if f.Secret() != "" {
		input("密码", "wrong-original-password")
		check(false)
		if tt.HasText(f.Secret()) || strings.Contains(s.Error(), "wrong-original-password") {
			t.Fatal("credential leaked from actual rejection")
		}
		input("密码", f.Secret())
		check(true)
	}
	click("保存密码")
	click("高级")
	input("后台连接上限", "3")
	input("SQL 会话上限", "3")
	click("确定")
	list, err := profiles.List(ctx)
	if err != nil || len(list) != 1 || s.Active() {
		t.Fatal("public save failed", err, s.Error())
	}
	p := list[0]
	stored, found, err := vault.Get(p.ID, "")
	if err != nil || f.Secret() != "" && (!found || stored != f.Secret()) || p.ManticoreOptions.MaxConnections != 3 || p.ManticoreOptions.SQLMaxConnections != 3 {
		t.Fatal("original credential/options not saved")
	}
	raw, err := json.Marshal(p)
	if err != nil || f.Secret() != "" && strings.Contains(string(raw), f.Secret()) {
		t.Fatal("credential entered persisted profile")
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = localdb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	profiles = connections.NewService(localdb.NewProfileStore(db))
	reopened, err := profiles.Get(ctx, p.ID)
	if err != nil || !reflect.DeepEqual(reopened, p) {
		t.Fatal("SQLite restart changed profile", err)
	}
	// Recreate the editor against the reopened service, retaining only the vault.
	s.Close()
	s = connectioneditor.New(connectioneditor.Dependencies{Profiles: profiles, Vault: vault, TestConnection: m.Test})
	t.Cleanup(s.Close)
	s.OpenProfile(reopened)
	check(true)
	session, err := m.ConnectSession(ctx, reopened, f.Secret())
	if err != nil {
		t.Fatal(err)
	}
	q, err := session.(contract.QueryProvider).ReserveQuery(92)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	if err = q.Preconnect(ctx); err != nil {
		t.Fatal(err)
	}
	generation := session.Generation()
	check(true)
	if !m.IsConnected(p.ID) || m.Generation(p.ID) != generation {
		t.Fatal("editor check replaced live session")
	}
	for _, language := range []string{"zh-Hans", "en"} {
		i18n.SetLocaleFunc(func() string { return language })
		tt.SetLocale(language)
		for _, tab := range []string{"常规", "高级"} {
			click(tab)
			for _, size := range [][2]int{{920, 780}, {720, 620}} {
				width, height = float32(size[0]), float32(size[1])
				tt.SetSize(size[0], size[1])
				tt.Frame()
				for _, label := range []string{"保存连接", "测试连接", "取消连接向导"} {
					r, ok := tt.Find(locales.Text(label))
					if !ok || r.W <= 0 || r.Y+r.H > height+1 || r.X+r.W > width+1 {
						t.Fatal("public control outside viewport", language, tab, label)
					}
				}
				f.Screenshot(t, tt, fmt.Sprintf("%s-%dx%d-editor-%s", language, size[0], size[1], tab))
			}
		}
	}
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	tt.SetLocale("zh-Hans")
	width, height = 920, 780
	tt.SetSize(920, 780)
	click("常规")
	// A failing vault rolls the SQLite update back to the original profile.
	input("连接名称", "must roll back")
	input("密码", "unsaved-credential")
	if f.Secret() == "" {
		click("保存密码")
	}
	vault.setErr = errors.New("owned fixture vault unavailable")
	s.Save()
	if s.Error() == "" || !s.Active() {
		t.Fatal("vault failure accepted")
	}
	after, err := profiles.Get(ctx, p.ID)
	retained, _, vaultErr := vault.Get(p.ID, "")
	// Restoring the original metadata is itself a persisted update.
	after.UpdatedAt = reopened.UpdatedAt
	if err != nil || vaultErr != nil || !reflect.DeepEqual(after, reopened) || retained != stored {
		t.Fatal("vault failure altered saved original")
	}
	vault.setErr = nil
	s.OpenProfile(reopened)
	check(true)
	// Disabling persistence removes the vault value; a later editor cannot inherit it.
	if f.Secret() != "" {
		click("保存密码")
	}
	s.Save()
	if s.Active() || s.Error() != "" {
		t.Fatal("save without credentials failed", s.Error())
	}
	if _, found, err = vault.Get(p.ID, ""); err != nil || found {
		t.Fatal("save without credentials retained secret")
	}
	after, err = profiles.Get(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.OpenProfile(after)
	check(f.Secret() == "")
	if f.Secret() != "" {
		input("密码", f.Secret())
		check(true)
	}
	if m.Generation(p.ID) != generation || !m.IsConnected(p.ID) {
		t.Fatal("failed/recovered checks altered live owner")
	}
	f.Evidence(t, "public-editor.json", map[string]any{"checks": checks, "successes": successes, "failures": failures, "authentication_enforced": f.Secret() != "", "sqlite_restart": true, "vault_rollback": true, "save_without_secret": true, "isolated_checks": true, "generation": generation})
}
