package shell

import (
	"context"
	"encoding/json"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/navigation"
	"github.com/nyakang/nyadb/internal/ui/objectworkspace"
)

func TestVictoriaMetricsNativePublicChooserStorageGridDefinitionAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_VICTORIAMETRICS_IT") != "1" {
		t.Skip("requires owned native VictoriaMetrics")
	}
	ctx := context.Background()
	u, err := url.Parse(os.Getenv("NYADB_VM_FAULT_ENDPOINT"))
	secret := os.Getenv("NYADB_VM_PASSWORD")
	if err != nil || u.Host == "" || secret == "" {
		t.Fatal("incomplete native fixture")
	}
	u.Scheme, u.User, u.Path, u.RawQuery = "victoriametrics", url.UserPassword("fixture", secret), "/prometheus", "lookback=7d"
	database, name := "metrics", "native144_window"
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
	tt.Type("VictoriaMetrics")
	tt.Frame()
	if err = tt.Click("选择 VictoriaMetrics"); err != nil {
		t.Fatal(err)
	}
	if err = tt.Click("下一步"); err != nil {
		t.Fatal(err)
	}
	if s.connectionEditor.Draft().Kind != connections.VictoriaMetrics || s.ConnectionWindowTitle() != "新建连接 (VictoriaMetrics)" {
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
	if p.Kind != connections.VictoriaMetrics || s.runtime.IsConnected(p.ID) {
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
	if !tt.HasText("本次 VictoriaMetrics 会话密码") {
		t.Fatal("native Basic session password label missing")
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
	if len(categories) != 2 || navigation.Parse(categories[0]).Category != "指标" || navigation.Parse(categories[1]).Category != "查询" {
		t.Fatal("native categories", categories)
	}
	node := navigation.Node{Kind: "object", ProfileID: p.ID, Database: database, Category: "指标", Object: name}
	s.submitNavigation(services, node)
	data := s.currentTab()
	if data.data == nil || data.data.Object() != n.Object("metric", name) {
		t.Fatal("native class reference changed")
	}
	wait(func() bool { return !data.data.Busy() })
	if s.workspaceTabCaption(data) != name {
		t.Fatal("native tab lost collection label")
	}
	if id, db, label, ok := s.activeTabObject(); !ok || id != p.ID || db != database || label != name {
		t.Fatal("active document navigation lost original collection label")
	}

	if data.data.Error() != "" || data.data.Page() == nil || len(data.data.Page().Rows) != 2 || data.data.Page().Rows[0][1].Text != "11.25" || data.data.Page().Rows[1][1].Text != "22.5" {
		t.Fatal("public sample grid lost configured window", data.data.Error())
	}
	s.submitNavigation(services, node)
	if s.currentTab() != data {
		t.Fatal("same metric opened duplicate document")
	}
	s.openMySQLStructure(services, database, name)
	definition := s.currentTab()
	if definition.object == nil || definition.object.Object() != data.data.Object() {
		t.Fatal("definition lost original class identity")
	}
	wait(func() bool { return !definition.object.Loading() })
	if definition.object.Error() != "" || !tt.HasText("指标字段（只读）") || tt.HasText("外键") || tt.HasText("设计表 · 只读结构") {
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
	if query.query == nil || query.query.Namespace() != n || query.query.Editor.Buffer.String() != "# MetricsQL\nup" {
		t.Fatal("native query startup lost scope")
	}
	query.query.Editor.Buffer.Set(name + "[7d]")
	tt.Frame()
	if err = tt.Click("运行完整或选中 MetricsQL 表达式"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return !query.query.Loading() })
	if query.query.Error() != "" || query.query.Result() == nil {
		t.Fatal("public native query failed", query.query.Error())
	}
	if tt.HasText("EXPLAIN") || tt.HasText("格式化 SQL") {
		t.Fatal("MetricsQL editor exposed SQL tools")
	}
	originalPage := data.data.Page()
	originalResult := query.query.Result()
	defer i18n.SetLocaleFunc(nil)
	for _, language := range []string{"zh-Hans", "en"} {
		i18n.SetLocaleFunc(func() string { return language })
		for _, frame := range []struct {
			name string
			tab  *tab
		}{{"grid", data}, {"definition", definition}, {"query", query}} {
			s.selectTab(frame.tab.id)
			tt.Frame()
			for _, size := range [][2]int{{1280, 800}, {720, 520}} {
				tt.SetSize(size[0], size[1])
				capture := tt
				capture.Frame()
				file, err := os.Create(filepath.Join(os.Getenv("NYADB_VM_EVIDENCE"), "native145-shell-"+language+"-"+frame.name+"-"+strconv.Itoa(size[0])+".png"))
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(file, capture.Image())
				closeErr := file.Close()
				if err != nil || closeErr != nil {
					t.Fatal("native workbench image failed")
				}
			}
		}
	}
	tt.SetSize(1280, 800)
	i18n.SetLocaleFunc(nil)
	s.selectTab(query.id)
	tt.Frame()
	request := `native144_window{site="must-not-replay145"}[7d]`
	query.query.Editor.Buffer.Set(request)
	tt.Frame()
	if err = tt.RightClick(p.Name); err != nil {
		t.Fatal(err)
	}
	if err = tt.ChooseMenuItem("关闭连接"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !query.query.NeedsRecovery() || query.query.Editor.Buffer.String() != request || data.data.Page() != nil {
		t.Fatal("disconnect lost retained text or scoped cleanup")
	}
	if err = tt.Click("恢复原连接"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
	if err = tt.Click("建立新物理会话（不执行现有 MetricsQL）"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return !query.query.NeedsRecovery() })
	if query.query.Loading() || query.query.Editor.Buffer.String() != request {
		t.Fatal("recovery executed retained request")
	}
	if _, err = os.Stat(filepath.Join(os.Getenv("NYADB_VM_EVIDENCE"), "unexpected145-replay.json")); !os.IsNotExist(err) {
		t.Fatal("recovery replayed retained MetricsQL")
	}
	evidence, _ := json.Marshal(map[string]any{"metric": name, "public_entry": true, "original_page": originalPage, "original_result": originalResult, "original_scope": n, "recovery_no_replay": true, "context_menu_disconnect": true, "original_data_document_reused": true, "empty_native_namespace_preserved": true, "saved_window_samples_preserved": true})
	if err = os.WriteFile(filepath.Join(os.Getenv("NYADB_VM_EVIDENCE"), "native145-shell.json"), evidence, 0600); err != nil {
		t.Fatal(err)
	}
}
