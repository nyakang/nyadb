package shell

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/services/milvus"
	"github.com/nyakang/nyadb/internal/services/queries"
	"github.com/nyakang/nyadb/internal/ui/navigation"
	"github.com/nyakang/nyadb/internal/ui/objectworkspace"
	"github.com/nyakang/nyadb/locales"
)

func TestMilvusObjectManagementShell(t *testing.T) {
	if os.Getenv("NYADB_MILVUS_MANAGEMENT_SHELL_IT") != "1" {
		t.Skip("owned native shell fixture required")
	}
	raw, e := os.ReadFile(os.Getenv("NYADB_MILVUS_DEPLOYMENT_FIXTURE"))
	if e != nil {
		t.Fatal(e)
	}
	var f struct {
		Password, CA, Evidence string
		Targets                []struct {
			Mode     int
			Endpoint string
		}
	}
	if json.Unmarshal(raw, &f) != nil || len(f.Targets) != 2 {
		t.Fatal("fixture")
	}
	pem, e := os.ReadFile(f.CA)
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		t.Fatal("CA")
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "milvus.fixture", MinVersion: tls.VersionTLS12}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 15 * time.Second}
	endpoint := f.Targets[0].Endpoint
	native := func(t *testing.T, op string, body any) json.RawMessage {
		t.Helper()
		raw, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		req, e := http.NewRequestWithContext(t.Context(), "POST", endpoint+"/v2/vectordb/"+op, bytes.NewReader(raw))
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Authorization", "Bearer root:"+f.Password)
		req.Header.Set("Content-Type", "application/json")
		res, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		raw, e = io.ReadAll(io.LimitReader(res.Body, milvus.ResponseLimit))
		if e != nil {
			t.Fatal(e)
		}
		var v struct{ Code int }
		if json.Unmarshal(raw, &v) != nil || v.Code != 0 || res.StatusCode != 200 || res.TLS == nil || len(res.TLS.VerifiedChains) == 0 {
			t.Fatalf("native %s: %s", op, raw)
		}
		return raw
	}
	for _, action := range []string{"rename_collection", "drop_collection", "drop_database"} {
		for _, mode := range []string{"complete", "unknown", "stale_guard", "parked_guard"} {
			t.Run(action+"_"+mode, func(t *testing.T) {
				db := "shell172_" + action + "_" + mode
				sibling := db + "_sibling"
				for _, name := range []string{db, sibling} {
					native(t, "databases/create", map[string]any{"dbName": name})
				}
				create := func(database, name string) {
					native(t, "collections/create", map[string]any{"dbName": database, "collectionName": name, "dimension": 2, "idType": "Int64", "autoID": false, "metricType": "COSINE", "params": map[string]any{"consistencyLevel": "Strong"}})
				}
				create(sibling, "source")
				if action != "drop_database" {
					create(db, "source")
					native(t, "entities/insert", map[string]any{"dbName": db, "collectionName": "source", "data": []any{map[string]any{"id": 1, "vector": []int{1, 0}, "title": "original"}}})
				}
				var writes atomic.Int32
				observed := make(chan []byte, 1)
				release := make(chan struct{})
				released := false
				proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					input, e := io.ReadAll(io.LimitReader(r.Body, milvus.RequestLimit))
					if e != nil {
						http.Error(w, "input", 502)
						return
					}
					req, e := http.NewRequestWithContext(r.Context(), r.Method, endpoint+r.URL.RequestURI(), bytes.NewReader(input))
					if e != nil {
						http.Error(w, "request", 502)
						return
					}
					req.Header.Set("Authorization", r.Header.Get("Authorization"))
					req.Header.Set("Content-Type", "application/json")
					res, e := client.Do(req)
					if e != nil {
						http.Error(w, "upstream", 502)
						return
					}
					defer res.Body.Close()
					body, e := io.ReadAll(io.LimitReader(res.Body, milvus.ResponseLimit))
					if e != nil {
						http.Error(w, "response", 502)
						return
					}
					if strings.HasSuffix(r.URL.Path, "/rename") || strings.HasSuffix(r.URL.Path, "/drop") {
						writes.Add(1)
						observed <- bytes.Clone(body)
						select {
						case <-release:
						case <-r.Context().Done():
							return
						}
						if mode == "unknown" {
							c, _, e := w.(http.Hijacker).Hijack()
							if e == nil {
								c.Close()
							}
							return
						}
					}
					w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
					w.WriteHeader(res.StatusCode)
					_, _ = w.Write(body)
				}))
				defer proxy.Close()
				defer func() {
					if !released {
						close(release)
					}
				}()
				s, _, profiles, _ := profileTestState(t)
				defer s.CloseMySQLSessions()
				dbruntime.RegisterBuiltins(s.runtime, nil)
				endpointURL, err := url.Parse(proxy.URL)
				if err != nil {
					t.Fatal(err)
				}
				endpointURL.Scheme, endpointURL.User, endpointURL.Path = "milvus", url.UserPassword("root", f.Password), "/default"
				endpointURL.RawQuery = "connect_timeout=3&request_timeout=15"
				imported, err := connections.ParseMilvusURI(endpointURL.String())
				if err != nil {
					t.Fatal(err)
				}
				p := imported.Profile
				p.Name = "Original Milvus fixture"
				profile, e := profiles.Create(t.Context(), p)
				if e != nil {
					t.Fatal(e)
				}
				p.Name = "Other Milvus fixture"
				other, e := profiles.Create(t.Context(), p)
				if e != nil {
					t.Fatal(e)
				}
				s.loadProfiles()
				var services ui.Services
				tt := ui.NewTester(func(c *ui.Context) { services = c.Services(); s.View(c) }, 1280, 800)
				wait := func(done func() bool) {
					t.Helper()
					end := time.Now().Add(30 * time.Second)
					for !done() && time.Now().Before(end) {
						tt.Frame()
						time.Sleep(time.Millisecond)
					}
					if !done() {
						t.Fatal("original shell did not settle")
					}
					tt.Frame()
				}
				click := func(label string) {
					t.Helper()
					if e := tt.Click(locales.Text(label)); e != nil {
						t.Fatal(label, e)
					}
					tt.Frame()
				}
				connect := func(p connections.Profile) {
					s.selectProfileByName(p.Name)
					s.sessions.Current().Password = f.Password
					tt.Frame()
					if e := tt.RightClick(p.Name); e != nil {
						t.Fatal(e)
					}
					if e := tt.ChooseMenuItem(locales.Text("打开连接")); e != nil {
						t.Fatal("public reconnect unavailable", e)
					}
					wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
					if s.sessions.StatusFor(p.ID) != "已连接" {
						t.Fatal(s.sessions.Current().Error)
					}
				}
				connect(other)
				connect(profile)
				w := s.sessions.Current()
				generation := w.Generation
				if generation == 1 {
					t.Fatal("private generation")
				}
				object := s.runtime.Namespace(profile.ID, db).Object("collection", "source")
				if action == "drop_database" {
					object = s.runtime.Namespace(profile.ID, db).Object("database", db)
				}
				s.openMySQLDatabase(services, sibling, false)
				wait(func() bool { return w.Pending == "" && w.Cache[sibling] != nil })
				s.openMySQLStructure(services, sibling, "source")
				unrelated := s.currentTab()
				wait(func() bool { return !unrelated.object.Loading() })
				if unrelated.object.Error() != "" {
					t.Fatal(unrelated.object.Error())
				}
				s.openMySQLDatabase(services, db, false)
				wait(func() bool { return w.Pending == "" && w.Cache[db] != nil })
				var data, structure *tab
				if action != "drop_database" {
					s.openMySQLData(services, db, "source")
					data = s.currentTab()
					if data.data == nil {
						t.Fatal("missing real data document")
					}
					wait(func() bool { return !data.data.Busy() })
					if data.data.Error() != "" {
						t.Fatal(data.data.Error())
					}
					click("批量编辑")
					if _, ok := tt.Find("original"); !ok {
						file, _ := os.Create(filepath.Join(f.Evidence, "management172-grid-missing-"+action+"-"+mode+".png"))
						if file != nil {
							_ = png.Encode(file, tt.Image())
							file.Close()
						}
						b, _ := json.Marshal(data.data.Page())
						_ = os.WriteFile(filepath.Join(f.Evidence, "management172-grid-missing-"+action+"-"+mode+".json"), b, 0600)
					}
					click("original")
					tt.Type("unsaved original entity")
					tt.Key(0, ui.KeyEnter)
					tt.Frame()
					if !data.data.HasDraft() {
						t.Fatal("real data draft not staged")
					}
					s.openMySQLStructure(services, db, "source")
					structure = s.currentTab()
					wait(func() bool { return !structure.object.Loading() })
					if structure.object.Error() != "" {
						t.Fatal(structure.object.Error())
					}
				}
				s.openQuery()
				query := s.currentTab()
				query.query.Editor.Buffer.Set("unsaved original native request")
				tt.Frame()
				// Enter through the actual navigator context menu.
				s.navigation.Tree.Open.Add(navigation.ConnectionKey(profile.ID))
				s.sessions.SelectDatabase(db)
				key := navigation.DatabaseNode(profile.ID, db).Key()
				label := "删除数据库…"
				if action != "drop_database" {
					key = navigation.Node{Kind: "object", ProfileID: profile.ID, Database: db, Category: "集合", Object: "source"}.Key()
					label = "删除集合"
					if action == "rename_collection" {
						label = "重命名集合"
					}
				}
				// A small host menu surface exercises the same native context callback while
				// the workbench remains the actual State and all operations use real sessions.
				menuTester := ui.NewTester(func(c *ui.Context) {
					ui.Button(c, "original target").ContextMenu(func(m *ui.Menu) { s.navigationContextMenu(c.Services(), key, m) })
				}, 400, 120)
				if e := menuTester.RightClick("original target"); e != nil {
					t.Fatal(e)
				}
				if !slices.Contains(menuTester.Menu(), locales.Text(label)) {
					t.Fatal("missing native menu", menuTester.Menu())
				}
				if e := menuTester.ChooseMenuItem(locales.Text(label)); e != nil {
					t.Fatal(e)
				}
				tt.Frame()
				original := s.currentTab()
				d := original.object
				if d == nil || !d.NativeObjectManagementMode() || d.Object() != object {
					t.Fatal("menu did not open original management")
				}
				s.openNativeObjectManagement(services, object, generation, action)
				if s.currentTab() != original {
					t.Fatal("duplicate native document")
				}
				form := contract.ObjectManagementDraft{Action: action}
				if action == "rename_collection" {
					form.Destination = "renamed"
				}
				prepare := func() {
					t.Helper()
					if !s.objectWorkspace.SetNativeObjectManagementForm(d, form) {
						t.Fatal("form")
					}
					s.objectWorkspace.ReadNativeObjectManagement(d, services.Invalidate)
					wait(func() bool { return !d.Loading() })
					if e := s.objectWorkspace.PrepareNativeObjectManagement(d); e != nil {
						t.Fatal(e)
					}
					s.objectWorkspace.SetNativeObjectConfirmation(d, object.Name, true, true)
					tt.Frame()
				}
				capture := func(stage string) {
					t.Helper()
					if mode != "complete" && !strings.HasPrefix(stage, "recovery") {
						return
					}
					defer i18n.SetLocaleFunc(nil)
					for _, lang := range []string{"zh-Hans", "en"} {
						i18n.SetLocaleFunc(func() string { return lang })
						for _, size := range [][2]int{{1280, 800}, {720, 520}} {
							picture := ui.NewTester(s.View, size[0], size[1])
							picture.Frame()
							path := filepath.Join(f.Evidence, fmt.Sprintf("management172-shell-%s-%s-%s-%d.png", action, stage, lang, size[0]))
							if strings.HasPrefix(stage, "recovery") {
								path = filepath.Join(f.Evidence, fmt.Sprintf("management173-shell-%s-%s-%s-%s-%d.png", action, mode, stage, lang, size[0]))
							}
							file, e := os.Create(path)
							if e != nil {
								t.Fatal(e)
							}
							e = png.Encode(file, picture.Image())
							file.Close()
							if e != nil {
								t.Fatal(e)
							}
						}
					}
					i18n.SetLocaleFunc(nil)
					tt.Frame()
				}
				prepare()
				capture("preview")
				s.objectWorkspace.SubmitNativeObjectManagement(d, services)
				tt.Frame()
				if !tt.HasText(locales.Text("保存查询更改？")) || d.Loading() || writes.Load() != 0 {
					t.Fatal("original SQL leave guard bypassed")
				}
				capture("guard")
				click("取消")
				if !slices.Contains(s.tabs, query) || data != nil && !slices.Contains(s.tabs, data) || structure != nil && !slices.Contains(s.tabs, structure) {
					t.Fatal("canceled guard removed documents")
				}
				s.selectTab(original.id)
				tt.Frame()
				click("返回编辑")
				prepare()
				s.objectWorkspace.SubmitNativeObjectManagement(d, services)
				tt.Frame()
				if mode == "parked_guard" {
					s.selectProfileByName(other.Name)
					click("放弃")
					if !slices.Contains(s.tabs, query) || !slices.Contains(s.tabs, original) || !slices.Contains(s.tabs, unrelated) || data != nil && !slices.Contains(s.tabs, data) || writes.Load() != 0 || d.Loading() {
						t.Fatalf("parked continuation: query=%t original=%t sibling=%t data=%t writes=%d loading=%t currentProfile=%d expectedOther=%d", slices.Contains(s.tabs, query), slices.Contains(s.tabs, original), slices.Contains(s.tabs, unrelated), data == nil || slices.Contains(s.tabs, data), writes.Load(), d.Loading(), s.sessions.Current().ProfileID, other.ID)
					}
					b, _ := json.Marshal(map[string]any{"writes": writes.Load(), "parked_guard_preserved": true, "original_generation": generation, "public_provider": true})
					if e = os.WriteFile(filepath.Join(f.Evidence, "management172-shell-"+action+"-"+mode+".json"), b, 0600); e != nil {
						t.Fatal(e)
					}
					return
				}
				if mode == "stale_guard" {
					replacement, e := s.runtime.ConnectSession(t.Context(), profile, f.Password)
					if e != nil {
						t.Fatal(e)
					}
					w.Generation = replacement.Generation()
					s.openQuery()
					fresh := s.currentTab()
					tt.Frame()
					s.selectTab(original.id)
					tt.Frame()
					click("放弃")
					if !slices.Contains(s.tabs, query) || !slices.Contains(s.tabs, fresh) || !slices.Contains(s.tabs, unrelated) || writes.Load() != 0 || d.Loading() {
						t.Fatal("old continuation affected replacement")
					}
					s.objectWorkspace.ReadNativeObjectManagement(d, nil)
					if d.Loading() {
						t.Fatal("old read followed replacement")
					}
					b, _ := json.Marshal(map[string]any{"writes": writes.Load(), "stale_guard_preserved": true, "original_generation": generation, "replacement_generation": replacement.Generation(), "public_provider": true})
					if e = os.WriteFile(filepath.Join(f.Evidence, "management172-shell-"+action+"-"+mode+".json"), b, 0600); e != nil {
						t.Fatal(e)
					}
					return
				}
				click("放弃")
				if data != nil {
					if !tt.HasText(locales.Text("待处理记录")) || !data.data.HasDraft() || writes.Load() != 0 {
						t.Fatal("native data draft was not guarded")
					}
					click("取消")
					if !slices.Contains(s.tabs, query) || !slices.Contains(s.tabs, data) || !data.data.HasDraft() {
						t.Fatal("canceled data guard disposed originals")
					}
					s.selectTab(original.id)
					tt.Frame()
					click("返回编辑")
					prepare()
					s.objectWorkspace.SubmitNativeObjectManagement(d, services)
					tt.Frame()
					if !tt.HasText(locales.Text("待处理记录")) {
						t.Fatal("data guard not resumed")
					}
					click("放弃")
				}
				if slices.Contains(s.tabs, query) || data != nil && slices.Contains(s.tabs, data) || structure != nil && slices.Contains(s.tabs, structure) || !slices.Contains(s.tabs, unrelated) {
					t.Fatal("affected tab cleanup")
				}
				var ack []byte
				select {
				case ack = <-observed:
				case <-time.After(20 * time.Second):
					t.Fatal("native write not observed")
				}
				s.sessions.Activate(other.ID)
				s.selectTab(unrelated.id)
				close(release)
				released = true
				// Completion is ready on the worker, but must stay parked by profile/document.
				deadline := time.Now().Add(150 * time.Millisecond)
				for time.Now().Before(deadline) {
					tt.Frame()
					time.Sleep(time.Millisecond)
				}
				if !d.Loading() || s.objectWorkspace.NativeObjectManagementResult(d).State != "" {
					t.Fatal("foreign profile consumed original receipt")
				}
				s.sessions.Activate(profile.ID)
				s.selectTab(unrelated.id)
				tt.Frame()
				if !d.Loading() {
					t.Fatal("foreign document consumed original receipt")
				}
				s.selectTab(original.id)
				wait(func() bool { return !d.Loading() })
				result := s.objectWorkspace.NativeObjectManagementResult(d)
				expected := "completed"
				if mode == "unknown" {
					expected = "unknown"
				}
				if result.State != expected || result.Preview.Generation != generation || writes.Load() != 1 {
					t.Fatal("original receipt lost", result.State, d.Error())
				}
				capture("receipt")
				s.objectWorkspace.VerifyNativeObjectManagement(d, services.Invalidate)
				wait(func() bool { return !d.Loading() })
				verification := s.objectWorkspace.NativeObjectManagementResult(d)
				if !verification.HasVerification || !verification.Matched || verification.State != expected || !reflect.DeepEqual(result.Receipt, verification.Receipt) {
					t.Fatal("verification replaced original receipt", d.Error())
				}
				if action == "drop_database" {
					wait(func() bool { return !slices.Contains(w.Databases, db) })
					if !slices.Contains(s.tabs, original) {
						t.Fatal("namespace prune lost receipt")
					}
				}
				if w.Cache[sibling] == nil {
					t.Fatal("unrelated metadata invalidated")
				}
				// Stale completion cannot invalidate a new publication's original cache.
				replacement, e := s.runtime.ConnectSession(t.Context(), profile, f.Password)
				if e != nil {
					t.Fatal(e)
				}
				w.Generation = replacement.Generation()
				w.Cache[db] = []contract.DBObject{{Name: "replacement cache"}}
				s.nativeObjectsChanged(services, objectworkspace.NativeObjectManagementEvent{Object: object, Generation: generation, Result: result})
				if len(w.Cache[db]) != 1 || w.Cache[db][0].Name != "replacement cache" {
					t.Fatal("old completion invalidated replacement")
				}
				tt.Frame()
				s.objectWorkspace.SubmitNativeObjectManagement(d, services)
				s.objectWorkspace.VerifyNativeObjectManagement(d, nil)
				if d.Loading() || writes.Load() != 1 || !reflect.DeepEqual(verification.Receipt, s.objectWorkspace.NativeObjectManagementResult(d).Receipt) {
					t.Fatal("replacement replayed or erased evidence")
				}
				if e := tt.RightClick(profile.Name); e != nil {
					t.Fatal(e)
				}
				if e := tt.ChooseMenuItem(locales.Text("关闭连接")); e != nil {
					t.Fatal("public disconnect unavailable", e)
				}
				tt.Frame()
				if s.runtime.IsConnected(profile.ID) || s.sessions.StatusFor(profile.ID) == "已连接" || tt.HasText(locales.Text("保留原对象草稿与证据？")) {
					t.Fatal("public disconnect blocked on retained object evidence")
				}
				if !reflect.DeepEqual(verification.Receipt, s.objectWorkspace.NativeObjectManagementResult(d).Receipt) || writes.Load() != 1 {
					t.Fatal("public disconnect changed original receipt or replayed mutation")
				}
				if !slices.Contains(s.tabs, original) || !d.NativeObjectManagementMode() {
					t.Fatal("disconnect discarded original receipt")
				}
				s.selectTab(original.id)
				capture("disconnected")
				var recoveryEvidence any
				if os.Getenv("NYADB_MILVUS_MANAGEMENT_RECOVERY_IT") == "1" {
					if s.objectWorkspace.CanRecoverNativeObjectManagement(d) {
						t.Fatal("disconnected recovery admitted")
					}
					s.selectProfileByName(other.Name)
					tt.Frame()
					if s.objectWorkspace.CanRecoverNativeObjectManagement(d) {
						t.Fatal("foreign active profile recovery admitted")
					}
					connect(profile)
					s.selectTab(original.id)
					tt.Frame()
					newGeneration := s.sessions.Current().Generation
					if newGeneration <= generation || !s.objectWorkspace.CanRecoverNativeObjectManagement(d) {
						t.Fatal("explicit original reconnect", d.Error())
					}
					click("恢复只读对象核验")
					if d.Loading() || writes.Load() != 1 || !s.objectWorkspace.CanVerifyNativeObjectManagement(d) || s.objectWorkspace.CanSubmitNativeObjectManagement(d) {
						t.Fatal("shell recovery replayed or reserved mutation", d.Error())
					}
					capture("recovery_ready")
					currentWorkspace := s.sessions.Current()
					currentWorkspace.Cache[db] = []contract.DBObject{{Name: "read-only verification cache"}}
					click("核验原对象操作")
					wait(func() bool { return !d.Loading() })
					recovered := s.objectWorkspace.NativeObjectManagementResult(d)
					if d.Error() != "" || !recovered.Matched || recovered.State != expected || recovered.Preview.Generation != generation || !reflect.DeepEqual(recovered.Receipt, result.Receipt) || writes.Load() != 1 {
						t.Fatal("shell recovered original receipt", d.Error())
					}
					if len(currentWorkspace.Cache[db]) != 1 || currentWorkspace.Cache[db][0].Name != "read-only verification cache" {
						t.Fatal("read-only recovery invalidated current cache")
					}
					capture("recovery_verified")
					path := filepath.Join(f.Evidence, "receipt173-shell-"+action+"-"+mode+".json")
					s.SetEngineFiles(func(string) (string, error) { return path, nil }, queries.WriteStream)
					tt.Frame()
					click("导出完整回执")
					wait(func() bool { _, e := os.Stat(path); return e == nil })
					file, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					var saved struct {
						Version                int
						Result                 contract.ObjectManagementResult
						VerificationGeneration uint64
						VerificationCurrent    bool
					}
					if json.Unmarshal(file, &saved) != nil || saved.Version != 1 || saved.Result.State != expected || saved.Result.Preview.Generation != generation || saved.VerificationGeneration != newGeneration || !saved.VerificationCurrent || !reflect.DeepEqual(saved.Result.Receipt, result.Receipt) {
						t.Fatal("shell durable original/public generation evidence")
					}
					capture("recovery_exported")
					recoveryEvidence = map[string]any{"result": recovered, "original_generation": generation, "verification_generation": newGeneration, "file": filepath.Base(path), "original_profile_reconnected": true, "foreign_active_profile_blocked": true, "cache_preserved": true, "no_replay": writes.Load() == 1}
				}

				independent := native(t, "databases/list", map[string]any{})
				if action != "drop_database" {
					independent = native(t, "collections/list", map[string]any{"dbName": db})
				}
				var list struct{ Data []string }
				if json.Unmarshal(independent, &list) != nil {
					t.Fatal("independent list")
				}
				if action == "drop_database" {
					if slices.Contains(list.Data, db) {
						t.Fatal("database remains")
					}
				} else if action == "drop_collection" {
					if len(list.Data) != 0 {
						t.Fatal("collection remains")
					}
				} else if !reflect.DeepEqual(list.Data, []string{"renamed"}) {
					t.Fatal("rename state", list.Data)
				}
				evidence := map[string]any{"result": result, "verification": verification, "native_original_response": json.RawMessage(ack), "independent_readback": independent, "writes": writes.Load(), "cancel_guard_preserved": true, "parked_original": true, "stale_event_preserved": true, "disconnect_receipt_retained": true, "public_session_menu": true, "public_provider": true, "native_desktop": false}
				if recoveryEvidence != nil {
					evidence["recovery"] = recoveryEvidence
				}
				b, e := json.MarshalIndent(evidence, "", "  ")
				if e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(filepath.Join(f.Evidence, "management172-shell-"+action+"-"+mode+".json"), b, 0600); e != nil {
					t.Fatal(e)
				}
			})
		}
	}
}
