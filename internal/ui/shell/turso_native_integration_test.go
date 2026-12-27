package shell

import (
	"context"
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

func tursoShellFixture(t *testing.T) connections.Profile {
	t.Helper()
	if os.Getenv("NYADB_TURSO_IT") != "1" {
		t.Skip("requires an explicitly owned libSQL/Turso fixture")
	}
	raw, err := os.ReadFile(filepath.Clean(os.Getenv("NYADB_TURSO_CONFIG")))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Host string
		Port uint16
	}
	if json.Unmarshal(raw, &cfg) != nil || cfg.Host != "127.0.0.1" || cfg.Port == 0 {
		t.Fatal("invalid private Turso fixture")
	}
	p, err := connections.Defaults(connections.Turso)
	if err != nil {
		t.Fatal(err)
	}
	p.Host, p.Port, p.TLSMode = cfg.Host, cfg.Port, "disable"
	return p
}
func tursoShellSQL(t *testing.T, p connections.Profile, sql string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"requests": []any{map[string]any{"type": "execute", "stmt": map[string]string{"sql": sql}}}})
	req, err := http.NewRequest(http.MethodPost, "http://"+p.Host+":"+strconv.Itoa(int(p.Port))+"/v2/pipeline", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		t.Fatalf("Turso setup status=%d body=%s", resp.StatusCode, raw)
	}
}

func TestTursoNativePublicChooserVaultGridAndRecovery(t *testing.T) {
	p := tursoShellFixture(t)
	table := "shell_turso_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	tursoShellSQL(t, p, "CREATE TABLE \""+table+"\" (id INTEGER PRIMARY KEY, note TEXT)")
	tursoShellSQL(t, p, "INSERT INTO \""+table+"\" VALUES (1,'shell Turso')")
	t.Cleanup(func() { tursoShellSQL(t, p, "DROP TABLE IF EXISTS \""+table+"\"") })
	s, _, profiles, _ := profileTestState(t)
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	s.SetConnectionWindowHost(func() {}, func() {})
	s.openConnectionDialog()
	ct := ui.NewTester(s.ConnectionWindowView, 920, 850)
	if err := ct.Click("搜索连接类型"); err != nil {
		t.Fatal(err)
	}
	ct.Type("Turso")
	ct.Frame()
	if err := ct.Click("选择 Turso"); err != nil {
		t.Fatal(err)
	}
	if err := ct.Click("下一步"); err != nil {
		t.Fatal(err)
	}
	if s.connectionEditor.Draft().Kind != connections.Turso {
		t.Fatal("chooser lost Turso identity")
	}
	u := url.URL{Scheme: "turso", Host: p.Host + ":" + strconv.Itoa(int(p.Port))}
	if err := s.connectionEditor.ImportURI(u.String()); err != nil {
		t.Fatal(err)
	}
	s.connectionEditor.Draft().Name = "native Turso shell"
	if err := ct.Click("测试连接"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for s.connectionEditor.Testing() && time.Now().Before(deadline) {
		ct.Frame()
		time.Sleep(time.Millisecond)
	}
	if s.connectionEditor.Testing() || s.connectionEditor.Error() != "" {
		t.Fatalf("Turso editor test failed: %q", s.connectionEditor.Error())
	}
	if err := ct.Click("确定"); err != nil {
		t.Fatal(err)
	}
	list, err := profiles.List(context.Background())
	if err != nil || len(list) != 1 || list[0].Kind != connections.Turso {
		t.Fatalf("saved Turso profile missing: %+v %v", list, err)
	}
	saved := list[0]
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
		t.Fatalf("Turso session not published: %+v", s.sessions.Current())
	}
	s.openMySQLDatabase(services, "main", true)
	for time.Now().Before(deadline) && (s.sessions.Current().Pending != "" || s.sessions.Current().Cache["main"] == nil) {
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
	if len(s.sessions.Current().Cache["main"]) == 0 {
		t.Fatalf("Turso metadata cache empty: pending=%q errors=%v", s.sessions.Current().Pending, s.sessions.Current().Errors)
	}
	s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: saved.ID, Database: "main", Object: table, Category: "表"})
	data := s.currentTab()
	for time.Now().Before(deadline) && data.data != nil && data.data.Busy() {
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
	if data.data == nil || data.data.Error() != "" || data.data.Page() == nil || len(data.data.Page().Rows) != 1 || data.data.Page().Rows[0][1].Value.Text != "shell Turso" {
		t.Fatalf("Turso grid failed: err=%q page=%+v", func() string {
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
		t.Fatal("Turso disconnect left live session")
	}
}
