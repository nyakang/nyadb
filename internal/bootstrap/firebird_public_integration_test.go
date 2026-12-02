package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/services/driverstore"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/testsupport/firebirdfixture"
	"github.com/nyakang/nyadb/internal/ui/connectioneditor"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestFirebirdNativePublicBootstrapEditorImportVaultAndLiveSession(t *testing.T) {
	f := firebirdfixture.Read(t)
	directory := filepath.Join(t.TempDir(), "drivers")
	packages := managedDriverPackages()
	configPath := filepath.Join(t.TempDir(), "config.sqlite")
	db, err := localdb.Open(configPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	profiles := connections.NewService(localdb.NewProfileStore(db))
	vault := &zooPublicVault{secrets: map[string]string{}}
	m := dbruntime.New()
	dbruntime.RegisterBuiltins(m, nil)
	defer m.Close()
	ctx := driverstore.WithRuntimeObserver(context.Background(), f.Started)
	resolve := func(dir string) string {
		if dir == "" {
			return directory
		}
		return dir
	}
	s := connectioneditor.New(connectioneditor.Dependencies{Profiles: profiles, Vault: vault, TestConnection: func(c context.Context, p connections.Profile, secret string) error {
		return m.Test(driverstore.WithRuntimeObserver(c, f.Started), p, secret)
	}, DriverPackages: connectioneditor.DriverPackages{
		List: func(c context.Context, k connections.Kind, d string) ([]connections.ManagedDriver, error) {
			return packages.List(c, k, resolve(d))
		},
		Import: func(c context.Context, k connections.Kind, d, file string) (connections.ManagedDriver, error) {
			return packages.Import(c, k, resolve(d), file)
		},
		Remove: packages.Remove,
	}})
	defer s.Close()
	locale := "zh-Hans"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	if err = s.OpenNew(connections.Firebird, ""); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, 920, 780) }, 920, 780)
	wait := func(pending func() bool) {
		t.Helper()
		until := time.Now().Add(150 * time.Second)
		for pending() && time.Now().Before(until) {
			tt.Frame()
			time.Sleep(2 * time.Millisecond)
		}
		tt.Frame()
		if pending() {
			t.Fatal("public editor job did not settle", s.Error())
		}
	}
	wait(s.DriverBusy)
	s.SetEngineFilePicker(func(k connectioneditor.EngineFile, row int, version uint64) {
		if k != connectioneditor.FirebirdDriverPackageFile {
			t.Error("foreign package picker")
		}
		s.SelectEngineFile(k, row, version, f.Archive)
	})
	if err = tt.Click(locales.Text("导入驱动包")); err != nil {
		t.Fatal(err)
	}
	wait(s.DriverBusy)
	pin := s.Draft().FirebirdOptions
	if pin.DriverVersion != f.Version || pin.DriverSHA256 != f.SHA256 || pin.DriverDirectory != directory {
		t.Fatal("public import lost exact package selection")
	}
	secret := os.Getenv("NYADB_FIREBIRD_PASSWORD")
	s.BeginURIFromEditor()
	options := url.Values{}
	if os.Getenv("NYADB_FIREBIRD_RACE") == "1" {
		options.Set("connect_timeout_seconds", "120")
	}
	uri := url.URL{Scheme: "firebird", Host: net.JoinHostPort(f.Host, strconv.Itoa(f.Port)), Path: "/" + f.Database, User: url.UserPassword("SYSDBA", secret), RawQuery: options.Encode()}
	if err = s.ImportURI(uri.String()); err != nil {
		t.Fatal(err)
	}
	if s.Draft().FirebirdOptions.DriverSHA256 != pin.DriverSHA256 || s.Draft().Database != f.Database {
		t.Fatal("URI lost server path or original package")
	}
	tt.Frame()
	if err = tt.Click(locales.Text("连接名称")); err != nil {
		t.Fatal(err)
	}
	tt.Command("selectAll")
	tt.Type("Public Firebird122")
	tt.Frame()
	if err = tt.Click(locales.Text("保存凭据")); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"en", "zh-Hans"} {
		locale = lang
		tt.Frame()
		f.Screenshot(t, tt, lang+"-firebird-public-editor122")
	}

	if err = tt.Click(locales.Text("高级")); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"en", "zh-Hans"} {
		locale = lang
		tt.Frame()
		f.Screenshot(t, tt, lang+"-firebird-public-advanced122")
	}
	if err = tt.Click(locales.Text("常规")); err != nil {
		t.Fatal(err)
	}
	if err = tt.Click(locales.Text("确定")); err != nil {
		t.Fatal(err)
	}
	list, err := profiles.List(context.Background())
	if err != nil || len(list) != 1 || s.Error() != "" || s.Active() {
		t.Fatal("public save failed", err, s.Error())
	}
	p := list[0]
	raw, _ := json.Marshal(p)
	if strings.Contains(string(raw), secret) {
		t.Fatal("temporary credential persisted in profile")
	}
	saved, found, err := vault.Get(p.ID, "")
	if err != nil || !found || saved != secret {
		t.Fatal("vault lost credential")
	}
	if p.Database != f.Database || p.FirebirdOptions.DriverSHA256 != f.SHA256 || p.FirebirdOptions.DriverDirectory != directory {
		t.Fatal("saved target or pin changed")
	}

	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := localdb.Open(configPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	restored := connections.NewService(localdb.NewProfileStore(reopened))
	loaded, err := restored.Get(context.Background(), p.ID)
	if err != nil || loaded.FirebirdOptions != p.FirebirdOptions || loaded.Database != p.Database || loaded.Username != p.Username {
		t.Fatal("restart changed target/options", err)
	}
	clone, err := restored.Duplicate(context.Background(), p.ID, "Public Firebird clone122")
	if err != nil || clone.ID == p.ID || clone.FirebirdOptions != p.FirebirdOptions || clone.Database != p.Database {
		t.Fatal("clone changed original target", err)
	}
	if _, found, err := vault.Get(clone.ID, ""); err != nil || found {
		t.Fatal("clone silently reused credential")
	}
	if err = m.Test(ctx, clone, secret); err != nil {
		t.Fatal("restarted cloned config failed real connection", err)
	}
	p = loaded
	session, err := m.ConnectSession(ctx, p, secret)
	if err != nil {
		t.Fatal("builtin Firebird connection", err)
	}
	q, err := session.(contract.QueryProvider).ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	r, err := q.Execute(context.Background(), p.Database, "CREATE TABLE PUB_BOOT122(ID INTEGER PRIMARY KEY,TXT VARCHAR(80) CHARACTER SET UTF8,RAW VARBINARY(8)); INSERT INTO PUB_BOOT122 VALUES(1,'public 中文😀',x'00FF80'); SELECT CURRENT_CONNECTION FROM RDB$DATABASE")
	if err != nil {
		t.Fatal(err)
	}
	attachment := r.Sets[0].Rows[0][0].Text
	s.OpenProfile(p)
	wait(s.DriverBusy)
	generation := m.Generation(p.ID)
	starts := f.Starts.Load()
	if err = tt.Click(locales.Text("测试连接")); err != nil {
		t.Fatal(err)
	}
	wait(s.Testing)
	if s.Error() != "" || m.Generation(p.ID) != generation || !m.IsConnected(p.ID) || f.Starts.Load() != starts+1 {
		t.Fatal("editor check changed live session", s.Error())
	}
	if err = packages.Remove(context.Background(), connections.Firebird, connections.ManagedDriver{Key: "firebird", Version: f.Version, SHA256: f.SHA256, Directory: directory}); !errors.Is(err, connections.ErrManagedDriverInUse) {
		t.Fatal("active package removal allowed", err)
	}
	if err = m.Test(ctx, p, "wrong-password122"); err == nil || strings.Contains(err.Error(), "wrong-password122") || m.Generation(p.ID) != generation {
		t.Fatal("wrong auth affected published session")
	}

	missing := p
	missing.FirebirdOptions.DriverSHA256 = strings.Repeat("b", 64)
	starts = f.Starts.Load()
	if err = m.Test(ctx, missing, secret); err == nil || f.Starts.Load() != starts || m.Generation(p.ID) != generation {
		t.Fatal("wrong package pin launched or replaced original session")
	}
	actual, err := q.Execute(context.Background(), p.Database, "SELECT CURRENT_CONNECTION FROM RDB$DATABASE; SELECT ID,TXT,RAW FROM PUB_BOOT122")
	if err != nil || actual.Sets[0].Rows[0][0].Text != attachment || actual.Sets[1].Rows[0][1].Text != "public 中文😀" || string(actual.Sets[1].Rows[0][2].Bytes) != string([]byte{0, 255, 128}) {
		t.Fatal("public check replaced attachment or exact values", err)
	}
	f.Evidence(t, "public-bootstrap122.json", map[string]any{"native_desktop": false, "builtin_registered": true, "exact_package_imported": true, "vault_kept_secret": true, "restart_and_clone_native_connection": true, "wrong_pin_before_launch": true, "stored_server_path": p.Database, "editor_check_preserved_original_attachment": true, "wrong_auth_preserved_live_session": true, "active_package_removal_rejected": true, "receipt": actual, "processes": f.Starts.Load()})

	q.Release()
	m.Close()
	if err = tt.Click(locales.Text("移除驱动包")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err = tt.Click(locales.Text("确认移除驱动包")); err != nil {
		t.Fatal(err)
	}
	wait(s.DriverBusy)
	packagesAfter, err := packages.List(context.Background(), connections.Firebird, directory)
	if err != nil || len(packagesAfter) != 0 || s.Draft().FirebirdOptions.DriverVersion != "" {
		t.Fatal("public package removal did not settle", err)
	}
	persisted, err := restored.Get(context.Background(), p.ID)
	if err != nil || persisted.FirebirdOptions.DriverSHA256 != f.SHA256 {
		t.Fatal("package removal altered saved profile pin", err)
	}
	s.Close()
}
