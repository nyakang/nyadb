package shell

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/navigation"
)

func hbaseShellFixture(t *testing.T) (connections.Profile, string) {
	t.Helper()
	if os.Getenv("NYADB_HBASE_IT") != "1" {
		t.Skip("requires an explicitly owned HBase REST fixture")
	}
	raw, err := os.ReadFile(filepath.Clean(os.Getenv("NYADB_HBASE_CONFIG")))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Host string
		Port uint16
	}
	if json.Unmarshal(raw, &cfg) != nil || cfg.Host != "127.0.0.1" || cfg.Port == 0 {
		t.Fatal("invalid private HBase fixture")
	}
	p, err := connections.Defaults(connections.HBase)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port = 0, "", cfg.Host, cfg.Port
	return p, ""
}

func hbaseShellRequest(t *testing.T, p connections.Profile, method, path string, value any) int {
	t.Helper()
	var body io.Reader
	if value != nil {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		body = strings.NewReader(string(raw))
	}
	req, err := http.NewRequest(method, "http://"+p.Host+":"+strconv.Itoa(int(p.Port))+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if value != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func TestHBaseNativePublicChooserVaultNavigationGridAndRecovery(t *testing.T) {
	p, password := hbaseShellFixture(t)
	table := "nyadb_shell_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	schema := map[string]any{"name": table, "ColumnSchema": []map[string]string{{"name": "cf", "VERSIONS": "1"}}}
	if status := hbaseShellRequest(t, p, http.MethodPut, "/default%3A"+table+"/schema", schema); status < 200 || status >= 300 {
		t.Fatalf("create HBase table status=%d", status)
	}
	t.Cleanup(func() { hbaseShellRequest(t, p, http.MethodDelete, "/default%3A"+table+"/schema", nil) })
	row := map[string]any{"Row": []map[string]any{{"key": base64.StdEncoding.EncodeToString([]byte("row1")), "Cell": []map[string]string{{"column": base64.StdEncoding.EncodeToString([]byte("cf:q")), "$": base64.StdEncoding.EncodeToString([]byte("shell"))}}}}}
	if status := hbaseShellRequest(t, p, http.MethodPut, "/default%3A"+table+"/cm93MQ==", row); status < 200 || status >= 300 {
		t.Fatalf("put HBase row status=%d", status)
	}
	s, _, profiles, _ := profileTestState(t)
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	s.SetConnectionWindowHost(func() {}, func() {})
	s.openConnectionDialog()
	ct := ui.NewTester(s.ConnectionWindowView, 920, 850)
	if err := ct.Click("搜索连接类型"); err != nil {
		t.Fatal(err)
	}
	ct.Type("HBase")
	ct.Frame()
	if err := ct.Click("选择 Apache HBase"); err != nil {
		t.Fatal(err)
	}
	if err := ct.Click("下一步"); err != nil {
		t.Fatal(err)
	}
	if s.connectionEditor.Draft().Kind != connections.HBase {
		t.Fatal("chooser lost HBase identity")
	}
	u := url.URL{Scheme: "hbase", Host: p.Host + ":" + strconv.Itoa(int(p.Port))}
	if err := s.connectionEditor.ImportURI(u.String()); err != nil {
		t.Fatal(err)
	}
	s.connectionEditor.Draft().Name = "native HBase shell"
	if err := ct.Click("保存密码"); err != nil {
		t.Fatal(err)
	}
	if err := ct.Click("测试连接"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for s.connectionEditor.Testing() && time.Now().Before(deadline) {
		ct.Frame()
		time.Sleep(time.Millisecond)
	}
	if s.connectionEditor.Testing() || s.connectionEditor.Error() != "" {
		t.Fatalf("HBase editor test failed: %q", s.connectionEditor.Error())
	}
	if err := ct.Click("确定"); err != nil {
		t.Fatal(err)
	}
	if _, normalizeErr := connections.NormalizeProfile(*s.connectionEditor.Draft()); normalizeErr != nil {
		t.Fatalf("HBase draft normalization failed after save click: %v draft=%+v", normalizeErr, s.connectionEditor.Draft())
	}
	list, err := profiles.List(context.Background())
	if err != nil || len(list) != 1 || list[0].Kind != connections.HBase {
		t.Fatalf("saved HBase profile missing: %+v %v dialog=%t draft=%+v editorErr=%q", list, err, s.connectionDialog, s.connectionEditor.Draft(), s.connectionEditor.Error())
	}
	saved := list[0]
	if stored, found, _ := vault.Get(saved.ID, ""); password != "" && (!found || stored != password) {
		t.Fatal("HBase vault credential changed")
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
		t.Fatalf("HBase session was not published: %+v", s.sessions.Current())
	}
	s.openMySQLDatabase(services, "default", true)
	for time.Now().Before(deadline) && s.sessions.Current().Pending != "" {
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
	if cache := s.sessions.Current().Cache["default"]; len(cache) == 0 {
		t.Fatalf("HBase metadata cache is empty after opening database: database=%q dbs=%v pending=%q errors=%v namespaces=%v", s.sessions.Current().Database, s.sessions.Current().Databases, s.sessions.Current().Pending, s.sessions.Current().Errors, s.sessions.Current().Namespaces)
	}
	s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: saved.ID, Database: "default", Object: table, Category: "表"})
	data := s.currentTab()
	for time.Now().Before(deadline) && data.data != nil && data.data.Busy() {
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
	if data.data == nil || data.data.Error() != "" || data.data.Page() == nil || len(data.data.Page().Rows) != 1 || data.data.Page().Rows[0][1].Value.Text != "shell" {
		t.Fatalf("HBase grid failed: tab=%+v pending=%q status=%q err=%q page=%+v", data, s.sessions.Current().Pending, s.sessions.StatusFor(saved.ID), func() string {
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
	s.disconnectMySQLSession()
	tt.Frame()
	if s.runtime.IsConnected(saved.ID) {
		t.Fatal("HBase disconnect left a live runtime session")
	}
}
