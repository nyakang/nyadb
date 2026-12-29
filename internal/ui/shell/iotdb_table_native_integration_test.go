package shell

import (
	"context"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	iotdbsvc "github.com/nyakang/nyadb/internal/services/iotdb"
	"github.com/nyakang/nyadb/internal/ui/navigation"
)

func iotdbTableShellFixture(t *testing.T) (connections.Profile, string) {
	t.Helper()
	if os.Getenv("NYADB_IOTDB_IT") != "1" {
		t.Skip("requires an explicitly owned IoTDB fixture")
	}
	p, err := connections.Defaults(connections.IoTDB)
	if err != nil {
		t.Fatal(err)
	}
	p.ID = 981201
	p.Name = "IoTDB table shell fixture"
	p.Host = getenvShell("NYADB_IOTDB_HOST", "127.0.0.1")
	p.Port = uint16(atoiShell(getenvShell("NYADB_IOTDB_PORT", "6667"), 6667))
	p.Username = getenvShell("NYADB_IOTDB_USER", "root")
	p.Database = ""
	p.IoTDBOptions.Dialect = "table"
	p, err = connections.NormalizeProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	return p, getenvShell("NYADB_IOTDB_PASSWORD", "root")
}

func getenvShell(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func atoiShell(value string, fallback int) int {
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > 65535 {
		return fallback
	}
	return n
}

func TestIoTDBTableNativePublicChooserGridAndRecovery(t *testing.T) {
	p, password := iotdbTableShellFixture(t)
	database := "nyadb_shell_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	setup, err := iotdbsvc.OpenSession(context.Background(), p, password)
	if err != nil {
		t.Fatal(err)
	}
	setupProvider := setup.(*iotdbsvc.Session)
	lease, err := setupProvider.ReserveQuery(981201)
	if err != nil {
		setup.Close()
		t.Fatal(err)
	}
	exec := func(source string) {
		t.Helper()
		if _, e := lease.Execute(context.Background(), database, source); e != nil {
			t.Fatal(e)
		}
	}
	exec("CREATE DATABASE \"" + database + "\"")
	exec("CREATE TABLE \"" + database + "\".\"events\" (time TIMESTAMP TIME, device STRING TAG, value INT64 FIELD)")
	exec("INSERT INTO \"" + database + "\".\"events\"(time,device,value) VALUES(1,'shell',42)")
	cleanup := func() {
		_, _ = lease.Execute(context.Background(), database, "DROP DATABASE \""+database+"\"")
		lease.Release()
		_ = setup.Close()
	}
	t.Cleanup(cleanup)

	s, _, profiles, _ := profileTestState(t)
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	s.SetConnectionWindowHost(func() {}, func() {})
	s.openConnectionDialog()
	ct := ui.NewTester(s.ConnectionWindowView, 920, 850)
	if err := ct.Click("搜索连接类型"); err != nil {
		t.Fatal(err)
	}
	ct.Type("IoTDB")
	ct.Frame()
	if err := ct.Click("选择 Apache IoTDB"); err != nil {
		t.Fatal(err)
	}
	if err := ct.Click("下一步"); err != nil {
		t.Fatal(err)
	}
	if s.connectionEditor.Draft().Kind != connections.IoTDB {
		t.Fatal("chooser lost IoTDB identity")
	}
	u := url.URL{Scheme: "iotdb", Host: p.Host + ":" + strconv.Itoa(int(p.Port)), Path: "/" + database}
	u.User = url.UserPassword(p.Username, password)
	query := u.Query()
	query.Set("sql_dialect", "table")
	u.RawQuery = query.Encode()
	if err := s.connectionEditor.ImportURI(u.String()); err != nil {
		t.Fatal(err)
	}
	s.connectionEditor.Draft().Name = "native IoTDB table shell"
	if err := ct.Click("密码"); err != nil {
		t.Fatal(err)
	}
	ct.Type(password)
	if err := ct.Click("保存密码"); err != nil {
		t.Fatal(err)
	}
	if err := ct.Click("测试连接"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(35 * time.Second)
	for s.connectionEditor.Testing() && time.Now().Before(deadline) {
		ct.Frame()
		time.Sleep(time.Millisecond)
	}
	if s.connectionEditor.Testing() || s.connectionEditor.Error() != "" {
		t.Fatalf("IoTDB editor test failed: %q", s.connectionEditor.Error())
	}
	if err := ct.Click("确定"); err != nil {
		t.Fatal(err)
	}
	list, err := profiles.List(context.Background())
	if err != nil || len(list) != 1 || list[0].Kind != connections.IoTDB || list[0].IoTDBOptions.Dialect != "table" {
		t.Fatalf("saved IoTDB table profile missing: %+v %v", list, err)
	}
	saved := list[0]
	// The URI password remains an editor-scoped secret. Seed the test vault
	// explicitly before opening the saved profile so the live shell path tests
	// session publication and grid recovery independently.
	if err := vault.Set(saved.ID, "", password); err != nil {
		t.Fatal(err)
	}
	s.selectProfileByName(saved.Name)
	var services ui.Services
	tt := ui.NewTester(func(c *ui.Context) { services = c.Services(); s.View(c) }, 1400, 950)
	if err := tt.Click("连接所选数据库"); err != nil {
		t.Fatal(err)
	}
	for time.Now().Before(deadline) && s.sessions.StatusFor(saved.ID) == "连接中" {
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
	if !s.runtime.IsConnected(saved.ID) {
		t.Fatalf("IoTDB table session was not published: %+v", s.sessions.Current())
	}
	s.openMySQLDatabase(services, database, true)
	for time.Now().Before(deadline) && s.sessions.Current().Pending != "" {
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
	if cache := s.sessions.Current().Cache[database]; len(cache) == 0 {
		t.Fatalf("IoTDB table metadata cache is empty: %+v", s.sessions.Current())
	}
	s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: saved.ID, Database: database, Object: "events", Category: "表"})
	data := s.currentTab()
	for time.Now().Before(deadline) && data.data != nil && data.data.Busy() {
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
	if data.data == nil || data.data.Error() != "" || data.data.Page() == nil || len(data.data.Page().Rows) != 1 || data.data.Page().Rows[0][2].Value.Text != "42" || data.data.Page().Editable == nil || !*data.data.Page().Editable {
		t.Fatalf("IoTDB table grid failed: err=%q page=%+v", func() string {
			if data.data == nil {
				return "nil"
			}
			return data.data.Error()
		}(), func() any {
			if data.data == nil {
				return nil
			}
			return data.data.Page()
		}())
	}
	if !s.objectCapabilitiesFor(saved.ID).EditableTables {
		t.Fatalf("IoTDB table capability was not published: %+v", s.objectCapabilitiesFor(saved.ID))
	}
	s.disconnectMySQLSession()
	tt.Frame()
	if s.runtime.IsConnected(saved.ID) {
		t.Fatal("IoTDB disconnect left a live runtime session")
	}
}
