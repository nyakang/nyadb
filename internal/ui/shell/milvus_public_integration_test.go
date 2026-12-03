package shell

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/milvus"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/navigation"
	"github.com/nyakang/nyadb/internal/ui/objectworkspace"
	"github.com/nyakang/nyadb/locales"
)

type milvusPublicTarget struct {
	Mode     int
	Endpoint string
}
type milvusPublicFixture struct {
	Password, CA, ClientCert, ClientKey, Evidence string
	Targets                                       []milvusPublicTarget
}

func (f milvusPublicFixture) config(mode int, endpoint string) connections.MilvusConfig {
	c := connections.MilvusConfig{Endpoint: endpoint, Username: "root", Database: "default", TLSMode: "verify-full", CAFile: f.CA, ServerName: "milvus.fixture", ConnectTimeoutSeconds: 3, RequestTimeoutSeconds: 40}
	if mode == 2 {
		c.ClientCertFile, c.ClientKeyFile = f.ClientCert, f.ClientKey
	}
	return c
}

func TestMilvusNativePublicChooserStorageGridDefinitionAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_MILVUS_PUBLIC_IT") != "1" {
		t.Skip("requires owned native Milvus")
	}
	raw, err := os.ReadFile(os.Getenv("NYADB_MILVUS_DEPLOYMENT_FIXTURE"))
	if err != nil {
		t.Fatal(err)
	}
	var f milvusPublicFixture
	if json.Unmarshal(raw, &f) != nil || len(f.Targets) != 2 {
		t.Fatal("incomplete native fixture")
	}
	for _, target := range f.Targets {
		name := "TLS"
		if target.Mode == 2 {
			name = "MTLS"
		}
		t.Run(name, func(t *testing.T) { testMilvusPublicWorkbench(t, f, target) })
	}
}

// Use net/http directly with CA, hostname and optional client-certificate
// verification, independently of the product parser and runtime adapter.
func milvusPublicReadback(t *testing.T, f milvusPublicFixture, target milvusPublicTarget, database, name string) json.RawMessage {
	t.Helper()
	pem, err := os.ReadFile(f.CA)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		t.Fatal("fixture CA")
	}
	policy := &tls.Config{RootCAs: roots, ServerName: "milvus.fixture", MinVersion: tls.VersionTLS12}
	if target.Mode == 2 {
		cert, err := tls.LoadX509KeyPair(f.ClientCert, f.ClientKey)
		if err != nil {
			t.Fatal(err)
		}
		policy.Certificates = []tls.Certificate{cert}
	}
	transport := &http.Transport{TLSClientConfig: policy}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
	body, err := json.Marshal(map[string]any{"dbName": database, "collectionName": name, "filter": "", "limit": 10, "outputFields": []string{"*"}, "consistencyLevel": "Strong"})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), "POST", target.Endpoint+"/v2/vectordb/entities/query", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer root:"+f.Password)
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, milvus.ResponseLimit))
	if err != nil || res.StatusCode != 200 || res.TLS == nil || len(res.TLS.VerifiedChains) == 0 {
		t.Fatal("independent TLS readback", err)
	}
	return raw
}

func testMilvusPublicWorkbench(t *testing.T, f milvusPublicFixture, target milvusPublicTarget) {
	ctx := t.Context()
	cfg := f.config(target.Mode, target.Endpoint)
	var admin *milvus.Client
	var err error
	deadline := time.Now().Add(90 * time.Second)
	for {
		admin, err = milvus.Open(ctx, cfg, f.Password)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("native public fixture readiness", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	defer admin.Close()
	database, name := "public174", "entities"
	run := func(operation string, body any) milvus.Receipt {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		receipt, err := admin.Do(ctx, milvus.Request{Method: "POST", Path: "/v2/vectordb/" + operation, Body: raw})
		if err != nil {
			t.Fatal("native setup", err)
		}
		return receipt
	}
	run("databases/create", map[string]any{"dbName": database})
	run("collections/create", map[string]any{"dbName": database, "collectionName": name, "dimension": 2, "metricType": "COSINE", "idType": "Int64", "autoID": false, "params": map[string]any{"consistencyLevel": "Strong"}})
	run("entities/insert", map[string]any{"dbName": database, "collectionName": name, "data": []any{map[string]any{"id": json.Number("9007199254740993"), "vector": []int{1, 0}, "title": "原始集合 中文"}}})
	u, err := url.Parse(target.Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	options := url.Values{"sslmode": {"verify-full"}, "ca_file": {f.CA}, "server_name": {"milvus.fixture"}}
	if target.Mode == 2 {
		options.Set("client_cert_file", f.ClientCert)
		options.Set("client_key_file", f.ClientKey)
	}
	u.Scheme, u.User, u.Path, u.RawQuery = "milvus", url.UserPassword("root", f.Password), "/"+database, options.Encode()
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
	tt.Type("Milvus")
	tt.Frame()
	if err = tt.Click("选择 Milvus"); err != nil {
		t.Fatal(err)
	}
	if err = tt.Click("下一步"); err != nil {
		t.Fatal(err)
	}
	if s.connectionEditor.Draft().Kind != connections.Milvus || s.ConnectionWindowTitle() != "新建连接 (Milvus)" {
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
	if p.Kind != connections.Milvus || s.runtime.IsConnected(p.ID) {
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
	if !tt.HasText("Milvus 会话密码") {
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
	n := contract.NamespaceRef{ProfileID: p.ID, Catalog: database}
	if w.Namespaces[database] != n {
		t.Fatal("public session replaced native empty namespace")
	}
	s.submitNavigation(services, navigation.DatabaseNode(p.ID, database))
	wait(func() bool { return w.Pending == "" && w.Cache[database] != nil })
	categories := s.navigation.Children(navigation.DatabaseNode(p.ID, database).Key())
	if len(categories) != 2 || navigation.Parse(categories[0]).Category != "集合" || navigation.Parse(categories[1]).Category != "查询" {
		t.Fatal("native categories", categories)
	}
	tt.Frame()
	for _, label := range []string{"自动递增值", "修改日期", "数据长度"} {
		if tt.HasText(locales.Text(label)) {
			t.Fatalf("native collection list shows relational column %q", label)
		}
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

	if data.data.Error() != "" || data.data.Page() == nil || len(data.data.Page().Rows) != 1 {
		t.Fatal("public grid lost native values", data.data.Error())
	}
	page := data.data.Page()
	key := slices.Index(page.Columns, "id")
	if key < 0 || page.Rows[0][key].Text != "9007199254740993" {
		t.Fatal("native integer key rounded")
	}
	// Exercise the sole shared grid through its injected public provider.
	s.dataWorkspace.EditCell(services, data.data, 0, "title", contract.Cell{Kind: contract.Text, Text: "updated 原始集合"})
	wait(func() bool { return !data.data.Busy() })
	if !data.data.HasDraft() {
		t.Fatal("public native edit unavailable")
	}
	s.dataWorkspace.Save(services, data.data)
	// The immutable confirmation deliberately keeps the edit busy until the
	// user confirms or cancels; readiness is the visible confirmation itself.
	wait(func() bool { return tt.HasText("确认 Milvus 实体写入") || !data.data.Busy() })
	if !tt.HasText("确认 Milvus 实体写入") {
		t.Fatal("public native write confirmation missing", data.data.Error())
	}
	if err = tt.Click("确认并提交更改"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return !data.data.Busy() })
	if data.data.HasDraft() || data.data.Error() != "" {
		t.Fatal("public native edit unsettled", data.data.Error())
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
	if s.workspaceTabCaption(definition) != name+" · 定义" {
		t.Fatal("native definition was labelled as SQL design")
	}
	if definition.object.Error() != "" || !tt.HasText("Milvus 原生定义（只读）") || tt.HasText("外键") || tt.HasText("SQL NULL / 未设置") || tt.HasText("自增") {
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
	if query.query == nil || query.query.Namespace() != n || query.query.Editor.Buffer.String() != "POST /v2/vectordb/databases/list\n{}" {
		t.Fatal("native query startup lost scope")
	}
	if !strings.HasPrefix(query.query.Name(), "Milvus REST ") {
		t.Fatal("native request tab was labelled as SQL")
	}
	tt.Frame()
	if err = tt.Click("运行 Milvus REST 请求"); err != nil {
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
			file, err := os.Create(filepath.Join(f.Evidence, "native174-shell-"+t.Name()[strings.LastIndex(t.Name(), "/")+1:]+"-"+language+"-"+frame.name+".png"))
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
	request := `POST /v2/vectordb/entities/insert
{"dbName":"` + database + `","collectionName":"` + name + `","data":[{"id":1742,"vector":[1,0],"title":"must-not-replay"}]}`
	query.query.Editor.Buffer.Set(request)
	tt.Frame()
	s.disconnectMySQLProfile(p.ID)
	tt.Frame()
	if s.sqlNamespace(p.ID, database) != n {
		t.Fatal("offline native database became an SQL schema")
	}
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
	// Editing the original profile while another real profile is active must
	// revoke only the original session and retain its unsent request.
	sibling := p
	sibling.ID, sibling.Name = 0, "Milvus sibling"
	sibling, err = profiles.Create(ctx, sibling)
	if err != nil {
		t.Fatal(err)
	}
	s.loadProfiles()
	s.selectProfileByName(sibling.Name)
	s.sessions.Current().Password = f.Password
	s.sessions.Connect(sibling, services.Invalidate)
	wait(func() bool { return s.sessions.StatusFor(sibling.ID) != "连接中" })
	if !s.runtime.IsConnected(sibling.ID) {
		t.Fatal("native sibling session failed")
	}
	siblingGeneration := s.runtime.Generation(sibling.ID)
	// The delayed values below are actual native collection snapshots. Hold
	// their callbacks to verify parking and stale-result rejection in the UI.
	s.selectProfileByName(p.Name)
	tt.Frame()
	metadata, err := s.runtime.Metadata(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	hold := func() (func(), <-chan struct{}) {
		observed := make(chan error, 1)
		released, returned := make(chan struct{}), make(chan struct{})
		var once sync.Once
		release := func() { once.Do(func() { close(released) }) }
		t.Cleanup(release)
		s.sessions.ObjectLister = func(ctx context.Context, id int64, db string) ([]contract.DBObject, error) {
			objects, e := metadata.Browse(ctx, contract.NamespaceRef{ProfileID: id, Catalog: db})
			observed <- e
			<-released
			return objects, e
		}
		invalidate := services.Invalidate
		s.sessions.LoadObjects(database, true, func() {
			// Invalidation follows publication to the private result channel.
			invalidate()
			close(returned)
		})
		select {
		case e := <-observed:
			if e != nil {
				t.Fatal("native metadata callback", e)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("native metadata did not finish")
		}
		return release, returned
	}
	awaitReturned := func(done <-chan struct{}) {
		t.Helper()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("native metadata callback did not return")
		}
		tt.Frame()
	}
	contains := func(name string) bool {
		return slices.ContainsFunc(s.sessions.Workspace(p.ID).Cache[database], func(o contract.DBObject) bool { return o.Ref == n.Object("collection", name) })
	}
	release, returned := hold()
	s.selectProfileByName(sibling.Name)
	tt.Frame()
	release()
	awaitReturned(returned)
	if s.sessions.Current().ProfileID != sibling.ID || s.sessions.Workspace(p.ID).Pending != database {
		t.Fatal("parked native metadata consumed or changed active profile")
	}
	s.selectProfileByName(p.Name)
	wait(func() bool { return s.sessions.Workspace(p.ID).Pending == "" })
	if !contains(name) {
		t.Fatal("original native snapshot lost on activation")
	}
	release, returned = hold()
	run("collections/create", map[string]any{"dbName": database, "collectionName": "fresh_metadata", "dimension": 2})
	s.sessions.ObjectLister = nil
	s.sessions.LoadObjects(database, true, services.Invalidate)
	wait(func() bool { return s.sessions.Workspace(p.ID).Pending == "" })
	if !contains("fresh_metadata") {
		t.Fatal("replacement native metadata missing")
	}
	release()
	awaitReturned(returned)
	if !contains("fresh_metadata") || !contains(name) {
		t.Fatal("late native metadata overwrote fresh cache")
	}
	s.selectProfileByName(sibling.Name)
	tt.Frame()
	s.connectionEditor.OpenProfile(p)
	s.connectionEditor.Draft().Database = "default"
	s.connectionEditor.Save()
	tt.Frame()
	if s.connectionEditor.Error() != "" || s.runtime.IsConnected(p.ID) || !s.runtime.IsConnected(sibling.ID) || s.runtime.Generation(sibling.ID) != siblingGeneration || !query.query.NeedsRecovery() || query.query.Editor.Buffer.String() != request {
		t.Fatal("profile edit invalidated foreign session or lost original request", s.connectionEditor.Error())
	}
	readback := milvusPublicReadback(t, f, target, database, name)
	var rows struct {
		Code int
		Data []struct {
			ID    json.Number `json:"id"`
			Title string      `json:"title"`
		}
	}
	if json.Unmarshal(readback, &rows) != nil || rows.Code != 0 || len(rows.Data) != 1 || rows.Data[0].ID.String() != "9007199254740993" || rows.Data[0].Title != "updated 原始集合" {
		t.Fatal("independent native readback lost edit or recovery replayed")
	}
	evidence, _ := json.Marshal(map[string]any{"collection": name, "public_entry": true, "original_scope": n, "recovery_no_replay": true, "original_data_document_reused": true, "native_database_preserved": true, "exact_native_key_preserved": true, "public_grid_edit": true, "native_collection_columns": true, "native_metadata_parked": true, "late_native_metadata_discarded": true, "profile_edit_original_only": true, "independent_readback": json.RawMessage(readback)})
	if err = os.WriteFile(filepath.Join(f.Evidence, "native174-shell-"+t.Name()[strings.LastIndex(t.Name(), "/")+1:]+".json"), evidence, 0600); err != nil {
		t.Fatal(err)
	}
}
