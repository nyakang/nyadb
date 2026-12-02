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
	"github.com/nyakang/nyadb/internal/services/chromadb"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/navigation"
	"github.com/nyakang/nyadb/internal/ui/objectworkspace"
)

func TestChromaNativePublicChooserStorageUUIDGridDefinitionAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_CHROMA_IT") != "1" {
		t.Skip("requires owned native ChromaDB")
	}
	ctx := context.Background()
	u, err := url.Parse(os.Getenv("NYADB_CHROMA_ENDPOINT"))
	secret := os.Getenv("NYADB_CHROMA_TOKEN")
	if err != nil || u.Host == "" || secret == "" {
		t.Fatal("incomplete native fixture")
	}
	u.Scheme, u.User, u.Path = "chromadb", url.UserPassword("default_tenant", secret), "/default_database"
	parsed, err := connections.ParseURI(u.String())
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := connections.ChromaProfileConfig(parsed.Profile)
	admin, err := chromadb.Open(ctx, cfg, secret)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	prefix := "/api/v2/tenants/default_tenant/databases/default_database/collections"
	run := func(method, path, body string) chromadb.Receipt {
		t.Helper()
		receipt, err := admin.Do(ctx, chromadb.Request{Method: method, Path: path, Body: []byte(body)})
		if err != nil {
			t.Fatal("native setup", err)
		}
		return receipt
	}
	name := "native129-ui"
	run("POST", prefix, `{"name":"`+name+`"}`)
	original, _, err := admin.Collection(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	run("POST", prefix+"/"+original.ID+"/add", `{"ids":["original"],"embeddings":[[1,0]],"documents":["原始集合 中文"],"metadatas":[{"big":9007199254740993}]}`)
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
	tt.Type("ChromaDB")
	tt.Frame()
	if err = tt.Click("选择 ChromaDB"); err != nil {
		t.Fatal(err)
	}
	if err = tt.Click("下一步"); err != nil {
		t.Fatal(err)
	}
	if s.connectionEditor.Draft().Kind != connections.ChromaDB || s.ConnectionWindowTitle() != "新建连接 (ChromaDB)" {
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
	if p.Kind != connections.ChromaDB || s.runtime.IsConnected(p.ID) {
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
	if !tt.HasText("ChromaDB 会话 Token") {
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
	n := contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Username, Schema: p.Database}
	if w.Namespaces[p.Database] != n {
		t.Fatal("public session lost tenant/database")
	}
	s.submitNavigation(services, navigation.DatabaseNode(p.ID, p.Database))
	wait(func() bool { return w.Pending == "" && w.Cache[p.Database] != nil })
	categories := s.navigation.Children(navigation.DatabaseNode(p.ID, p.Database).Key())
	if len(categories) != 2 || navigation.Parse(categories[0]).Category != "集合" || navigation.Parse(categories[1]).Category != "查询" {
		t.Fatal("native categories", categories)
	}
	node := navigation.Node{Kind: "object", ProfileID: p.ID, Database: p.Database, Category: "集合", Object: name}
	s.submitNavigation(services, node)
	data := s.currentTab()
	if data.data == nil || data.data.Object() != n.Object("collection", original.ID) {
		t.Fatal("label replaced native UUID")
	}
	wait(func() bool { return !data.data.Busy() })
	if s.workspaceTabCaption(data) != name {
		t.Fatal("native tab displayed UUID instead of collection label")
	}
	if id, db, label, ok := s.activeTabObject(); !ok || id != p.ID || db != p.Database || label != name {
		t.Fatal("active document navigation lost original collection label")
	}

	if data.data.Error() != "" || data.data.Page() == nil || len(data.data.Page().Rows) != 1 || data.data.Page().Rows[0][1].Text != "原始集合 中文" || !strings.Contains(data.data.Page().Rows[0][2].Text, "9007199254740993") {
		t.Fatal("public grid lost native values", data.data.Error())
	}
	s.submitNavigation(services, node)
	if s.currentTab() != data {
		t.Fatal("same original UUID opened duplicate document")
	}
	s.openMySQLStructure(services, p.Database, name)
	definition := s.currentTab()
	if definition.object == nil || definition.object.Object() != data.data.Object() {
		t.Fatal("definition lost original UUID")
	}
	wait(func() bool { return !definition.object.Loading() })
	if definition.object.Error() != "" || !tt.HasText("ChromaDB 原生定义（只读）") || tt.HasText("外键") {
		t.Fatal("native definition failed", definition.object.Error())
	}
	s.openMySQLStructure(services, p.Database, name)
	if s.currentTab() != definition {
		t.Fatal("native definition identity not reused")
	}
	// Object search must use the same captured UUID, not infer it from the label.
	for _, object := range w.Cache[p.Database] {
		if object.Ref.Name == original.ID {
			s.openSearchObject(services, p.ID, w.Generation, objectworkspace.ObjectSearchEntry{Namespace: contract.Namespace{Ref: n, Label: p.Database}, Object: object})
		}
	}
	if s.currentTab() != data {
		t.Fatal("object search lost original document")
	}
	s.openQuery()
	query := s.currentTab()
	if query.query == nil || query.query.Namespace() != n || query.query.Editor.Buffer.String() != "GET /api/v2/version" {
		t.Fatal("native query startup lost scope")
	}
	tt.Frame()
	if err = tt.Click("运行 ChromaDB REST 请求"); err != nil {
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
			file, err := os.Create(filepath.Join(os.Getenv("NYADB_CHROMA_EVIDENCE"), "native129-shell-"+language+"-"+frame.name+".png"))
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
	// A same-name recreation cannot select the old original document.
	run("DELETE", prefix+"/"+name, "")
	run("POST", prefix, `{"name":"`+name+`"}`)
	replacement, _, err := admin.Collection(ctx, name)
	if err != nil || replacement.ID == original.ID {
		t.Fatal("native recreation failed", err)
	}
	s.loadMySQLObjects(services, p.Database, true)
	wait(func() bool { return w.Pending == "" })
	s.submitNavigation(services, node)
	newData := s.currentTab()
	if newData == data || newData.data == nil || newData.data.Object() != n.Object("collection", replacement.ID) {
		t.Fatal("replacement inherited original document")
	}
	wait(func() bool { return !newData.data.Busy() })
	if newData.data.Error() != "" || len(newData.data.Page().Rows) != 0 {
		t.Fatal("replacement did not retain empty native state", newData.data.Error())
	}
	s.selectTab(query.id)
	tt.Frame()
	request := "POST " + prefix + "/" + replacement.ID + "/add\n" + `{"ids":["must-not-replay"],"embeddings":[[1,0]]}`
	query.query.Editor.Buffer.Set(request)
	tt.Frame()
	s.disconnectMySQLProfile(p.ID)
	tt.Frame()
	if !query.query.NeedsRecovery() || query.query.Editor.Buffer.String() != request || data.data.Page() != nil || newData.data.Page() != nil {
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
	readback := run("POST", prefix+"/"+replacement.ID+"/get", `{"include":["documents"]}`)
	var rows struct {
		IDs []string `json:"ids"`
	}
	if json.Unmarshal(readback.Body, &rows) != nil || len(rows.IDs) != 0 {
		t.Fatal("recovery replayed retained write")
	}
	evidence, _ := json.Marshal(map[string]any{"original": original, "replacement": replacement, "public_entry": true, "original_scope": n, "recovery_no_replay": true, "original_data_document_reused": true, "same_name_replacement_isolated": true})
	if err = os.WriteFile(filepath.Join(os.Getenv("NYADB_CHROMA_EVIDENCE"), "native129-shell.json"), evidence, 0600); err != nil {
		t.Fatal(err)
	}
}
