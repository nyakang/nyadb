package shell

import (
	"context"
	"encoding/json"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/weaviate"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/navigation"
	"github.com/nyakang/nyadb/internal/ui/objectworkspace"
)

func TestWeaviateNativePublicChooserStorageGridDefinitionAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_WEAVIATE_IT") != "1" {
		t.Skip("requires owned native Weaviate")
	}
	ctx := context.Background()
	u, err := url.Parse(os.Getenv("NYADB_WEAVIATE_ENDPOINT"))
	secret := os.Getenv("NYADB_WEAVIATE_TOKEN")
	if err != nil || u.Host == "" || secret == "" {
		t.Fatal("incomplete native fixture")
	}
	u.Scheme, u.User, u.Path = "weaviate", url.UserPassword("", secret), ""
	parsed, err := connections.ParseURI(u.String())
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := connections.WeaviateProfileConfig(parsed.Profile)
	admin, err := weaviate.Open(ctx, cfg, secret)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	database := "Weaviate"
	run := func(method, path, body string) weaviate.Receipt {
		t.Helper()
		receipt, err := admin.Do(ctx, weaviate.Request{Method: method, Path: path, Body: []byte(body)})
		if err != nil {
			t.Fatal("native setup", err)
		}
		return receipt
	}
	name := "Public137Objects"
	run("POST", "/v1/schema", `{"class":"`+name+`","vectorizer":"none","properties":[{"name":"text","dataType":["text"]},{"name":"exact","dataType":["int"]}]}`)
	run("POST", "/v1/objects", `{"class":"`+name+`","id":"00000000-0000-4000-8000-000000001371","vector":[1,0],"properties":{"text":"原始集合 中文","exact":9007199254740993}}`)
	s, _, profiles, path := profileTestState(t)
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	var services ui.Services
	tt := ui.NewTester(func(c *ui.Context) { services = c.Services(); s.View(c) }, 1280, 800)
	wait := func(done func() bool) {
		t.Helper()
		end := time.Now().Add(45 * time.Second)
		for !done() && time.Now().Before(end) {
			tt.Frame()
			time.Sleep(2 * time.Millisecond)
		}
		if !done() {
			t.Fatal("native public UI did not settle")
		}
		tt.Frame()
	}
	s.openConnectionDialog()
	tt.Frame()
	if err = tt.Click("搜索连接类型"); err != nil {
		t.Fatal(err)
	}
	tt.Type("Weaviate")
	tt.Frame()
	if err = tt.Click("选择 Weaviate"); err != nil {
		t.Fatal(err)
	}
	if err = tt.Click("下一步"); err != nil {
		t.Fatal(err)
	}
	if s.connectionEditor.Draft().Kind != connections.Weaviate || s.ConnectionWindowTitle() != "新建连接 (Weaviate)" {
		t.Fatal("public chooser lost native product")
	}
	if err = s.connectionEditor.ImportURI(u.String()); err != nil {
		t.Fatal(err)
	}
	s.connectionStep = 1
	s.updateConnectionWindowTitle()
	tt.Frame()
	if err = tt.Click("保存凭据"); err != nil {
		t.Fatal(err)
	}
	if err = tt.Click("测试连接"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return !s.connectionEditor.Testing() })
	if s.connectionEditor.Error() != "" {
		t.Fatal(s.connectionEditor.Error())
	}
	if err = tt.Click("保存连接"); err != nil {
		t.Fatal(err)
	}
	list, err := profiles.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatal("public save failed", err)
	}
	p := list[0]
	if p.Kind != connections.Weaviate || s.runtime.IsConnected(p.ID) {
		t.Fatal("save changed kind or connected")
	}
	s.CloseMySQLSessions()
	db, err := localdb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s = NewWithProfiles(connections.NewService(localdb.NewProfileStore(db)))
	s.SetCredentialVault(vault)
	defer s.CloseMySQLSessions()
	tt = ui.NewTester(func(c *ui.Context) { services = c.Services(); s.View(c) }, 1280, 800)
	s.selectProfileByName(p.Name)
	tt.Frame()
	if !tt.HasText("Weaviate 会话 Token") {
		t.Fatal("native session token label missing")
	}
	if err = tt.Click("连接所选数据库"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
	w := s.sessions.Current()
	if w.Status != "已连接" {
		t.Fatal(w.Error)
	}
	n := contract.NamespaceRef{ProfileID: p.ID}
	if w.Namespaces[database] != n {
		t.Fatal("public session replaced native empty namespace")
	}
	s.submitNavigation(services, navigation.DatabaseNode(p.ID, database))
	wait(func() bool { return w.Pending == "" && w.Cache[database] != nil })
	categories := s.navigation.Children(navigation.DatabaseNode(p.ID, database).Key())
	if len(categories) != 2 || navigation.Parse(categories[0]).Category != "集合" || navigation.Parse(categories[1]).Category != "查询" {
		t.Fatal("native categories", categories)
	}
	node := navigation.Node{Kind: "object", ProfileID: p.ID, Database: database, Category: "集合", Object: name}
	s.submitNavigation(services, node)
	data := s.currentTab()
	if data.data == nil || data.data.Object() != n.Object("collection", name) {
		t.Fatal("native class reference changed")
	}
	wait(func() bool { return !data.data.Busy() })
	if s.workspaceTabCaption(data) != name {
		t.Fatal("native tab lost collection label")
	}
	if id, db, label, ok := s.activeTabObject(); !ok || id != p.ID || db != database || label != name {
		t.Fatal("active document navigation lost original collection label")
	}

	if data.data.Error() != "" || data.data.Page() == nil || len(data.data.Page().Rows) != 1 || !strings.Contains(data.data.Page().Rows[0][2].Text, "原始集合 中文") || !strings.Contains(data.data.Page().Rows[0][2].Text, "9007199254740992") {
		t.Fatal("public grid lost native values", data.data.Error())
	}
	s.submitNavigation(services, node)
	if s.currentTab() != data {
		t.Fatal("same native class opened duplicate document")
	}
	s.openMySQLStructure(services, database, name)
	definition := s.currentTab()
	if definition.object == nil || definition.object.Object() != data.data.Object() {
		t.Fatal("definition lost original class identity")
	}
	wait(func() bool { return !definition.object.Loading() })
	if definition.object.Error() != "" || !tt.HasText("Weaviate 原生定义（只读）") || tt.HasText("外键") {
		t.Fatal("native definition failed", definition.object.Error())
	}
	s.openMySQLStructure(services, database, name)
	if s.currentTab() != definition {
		t.Fatal("native definition identity not reused")
	}
	// Object search must reuse the captured qualified class reference.
	for _, object := range w.Cache[database] {
		if object.Ref.Name == name {
			s.openSearchObject(services, p.ID, w.Generation, objectworkspace.ObjectSearchEntry{Namespace: contract.Namespace{Ref: n, Label: database}, Object: object})
		}
	}
	if s.currentTab() != data {
		t.Fatal("object search lost original document")
	}
	s.openQuery()
	query := s.currentTab()
	if query.query == nil || query.query.Namespace() != n || query.query.Editor.Buffer.String() != "GET /v1/meta" {
		t.Fatal("native query startup lost scope")
	}
	tt.Frame()
	if err = tt.Click("运行 Weaviate REST 请求"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return !query.query.Loading() })
	if query.query.Error() != "" || query.query.Result() == nil {
		t.Fatal("public native query failed", query.query.Error())
	}
	if tt.HasText("EXPLAIN") || tt.HasText("格式化 SQL") {
		t.Fatal("native REST editor exposed SQL tools")
	}
	defer i18n.SetLocaleFunc(nil)
	for _, language := range []string{"zh-Hans", "en"} {
		i18n.SetLocaleFunc(func() string { return language })
		for _, frame := range []struct {
			name string
			tab  *tab
		}{{"grid", data}, {"definition", definition}, {"query", query}} {
			s.selectTab(frame.tab.id)
			tt.Frame()
			file, err := os.Create(filepath.Join(os.Getenv("NYADB_WEAVIATE_EVIDENCE"), "native137-shell-"+language+"-"+frame.name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(file, tt.Image())
			closeErr := file.Close()
			if err != nil || closeErr != nil {
				t.Fatal("native workbench image failed")
			}
		}
	}
	i18n.SetLocaleFunc(nil)
	s.selectTab(query.id)
	tt.Frame()
	request := `POST /v1/objects
{"class":"` + name + `","id":"00000000-0000-4000-8000-000000001372","vector":[1,0],"properties":{"text":"must-not-replay"}}`
	query.query.Editor.Buffer.Set(request)
	tt.Frame()
	s.disconnectMySQLProfile(p.ID)
	tt.Frame()
	if !query.query.NeedsRecovery() || query.query.Editor.Buffer.String() != request || data.data.Page() != nil {
		t.Fatal("disconnect lost retained text or scoped cleanup")
	}
	if err = tt.Click("恢复原连接"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
	if err = tt.Click("建立新会话（不执行现有请求）"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return !query.query.NeedsRecovery() })
	if query.query.Loading() || query.query.Editor.Buffer.String() != request {
		t.Fatal("recovery executed retained request")
	}
	readback := run("GET", "/v1/objects?class="+name, "")
	var rows struct {
		Objects []json.RawMessage `json:"objects"`
	}
	if json.Unmarshal(readback.Body, &rows) != nil || len(rows.Objects) != 1 {
		t.Fatal("recovery replayed retained write")
	}
	evidence, _ := json.Marshal(map[string]any{"class": name, "public_entry": true, "original_scope": n, "recovery_no_replay": true, "original_data_document_reused": true, "empty_native_namespace_preserved": true, "native_numeric_rounding_preserved": true})
	if err = os.WriteFile(filepath.Join(os.Getenv("NYADB_WEAVIATE_EVIDENCE"), "native137-shell.json"), evidence, 0600); err != nil {
		t.Fatal(err)
	}
}
