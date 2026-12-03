package objectworkspace

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/milvus"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestMilvusObjectManagementWorkspace(t *testing.T) {
	if os.Getenv("NYADB_MILVUS_MANAGEMENT_UI_IT") != "1" {
		t.Skip("owned native management UI fixture required")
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
	endpoint := f.Targets[0].Endpoint
	cfg := connections.MilvusConfig{Endpoint: endpoint, Username: "root", Database: "default", TLSMode: "verify-full", CAFile: f.CA, ServerName: "milvus.fixture", ConnectTimeoutSeconds: 3, RequestTimeoutSeconds: 5}
	admin, e := milvus.Open(t.Context(), cfg, f.Password)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close()
	native := func(op string, body any) milvus.Receipt {
		t.Helper()
		raw, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		r, e := admin.Do(t.Context(), milvus.Request{Method: "POST", Path: "/v2/vectordb/" + op, Body: raw})
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	pem, e := os.ReadFile(f.CA)
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		t.Fatal("CA")
	}
	for _, action := range []string{"rename_collection", "drop_collection", "drop_database"} {
		for _, mode := range []string{"complete", "unknown"} {
			t.Run(action+"_"+mode, func(t *testing.T) {
				db := "ui172_" + action + "_" + mode
				native("databases/create", map[string]any{"dbName": db})
				if action != "drop_database" {
					native("collections/create", map[string]any{"dbName": db, "collectionName": "original", "dimension": 2, "metricType": "COSINE", "idType": "Int64", "autoID": false, "params": map[string]any{"consistencyLevel": "Strong"}})
					native("entities/insert", map[string]any{"dbName": db, "collectionName": "original", "data": []any{map[string]any{"id": 9007199254740993, "vector": []int{1, 0}, "title": "kept"}}})
				}
				transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "milvus.fixture", MinVersion: tls.VersionTLS12}}
				defer transport.CloseIdleConnections()
				client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
				observed := make(chan []byte, 1)
				var writes atomic.Int32
				proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					input, e := io.ReadAll(io.LimitReader(r.Body, milvus.RequestLimit))
					if e != nil {
						http.Error(w, "input", 502)
						return
					}
					request, e := http.NewRequestWithContext(r.Context(), r.Method, endpoint+r.URL.RequestURI(), bytes.NewReader(input))
					if e != nil {
						http.Error(w, "request", 502)
						return
					}
					request.Header.Set("Authorization", r.Header.Get("Authorization"))
					request.Header.Set("Content-Type", "application/json")
					response, e := client.Do(request)
					if e != nil {
						http.Error(w, "upstream", 502)
						return
					}
					defer response.Body.Close()
					raw, e := io.ReadAll(io.LimitReader(response.Body, milvus.ResponseLimit))
					if e != nil {
						http.Error(w, "native response", 502)
						return
					}
					if strings.HasSuffix(r.URL.Path, "/drop") || strings.HasSuffix(r.URL.Path, "/rename") {
						writes.Add(1)
						observed <- bytes.Clone(raw)
						if mode == "unknown" {
							connection, _, e := w.(http.Hijacker).Hijack()
							if e == nil {
								connection.Close()
							}
							return
						}
					}
					w.Header().Set("Content-Type", response.Header.Get("Content-Type"))
					w.WriteHeader(response.StatusCode)
					w.Write(raw)
				}))
				defer proxy.Close()
				config := cfg
				config.Endpoint = proxy.URL
				config.TLSMode = "disable"
				config.CAFile = ""
				config.ServerName = ""
				session, e := milvus.OpenScopedSession(t.Context(), 172, config, f.Password)
				if e != nil {
					t.Fatal(e)
				}
				defer session.Close()
				object := session.Namespace(db).Object("table", "original")
				if action == "drop_database" {
					object = session.Namespace(db).Object("database", db)
				}
				current := Session{ProfileID: 172, Connected: true, Generation: session.Generation()}
				activeDocument := uint64(17201)
				var next func(ui.Services)
				events := []NativeObjectManagementEvent{}
				s := New(Dependencies{Session: func() Session { return current }, SessionFor: func(id int64) Session {
					return Session{ProfileID: id, Connected: current.Connected, Generation: current.Generation}
				}, DocumentActive: func(id uint64) bool { return activeDocument == id }, NativeObjectManagementFor: func(id int64) (contract.ObjectManagementProvider, error) {
					if id != 172 {
						return nil, contract.ErrRevoked
					}
					return session, nil
				}, BeforeNativeObjects: func(_ ui.Services, id, generation uint64, p contract.ObjectManagementPreview, continuation func(ui.Services)) bool {
					if id != 17201 || generation != 1 || p.Object != object {
						t.Error("foreign host guard")
					}
					p.Request.Body[0] = '!'
					next = continuation
					return true
				}, NativeObjectsChanged: func(_ ui.Services, e NativeObjectManagementEvent) { events = append(events, e) }})
				defer s.CloseAll()
				d := s.OpenNativeObjectManagement(17201, object, action)
				if d == nil {
					t.Fatal("document")
				}
				var services ui.Services
				tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); services = c.Services(); s.View(c, d) }, 1280, 800)
				tt.Frame()
				wait := func() {
					t.Helper()
					until := time.Now().Add(20 * time.Second)
					for d.loading {
						if time.Now().After(until) {
							t.Fatal("UI did not settle")
						}
						s.Consume(services)
						time.Sleep(time.Millisecond)
					}
					if d.err != "" {
						t.Log(d.err)
					}
				}
				capture := func(stage string) {
					t.Helper()
					locale := "en"
					i18n.SetLocaleFunc(func() string { return locale })
					defer i18n.SetLocaleFunc(nil)
					for _, language := range []string{"en", "zh-Hans"} {
						locale = language
						for _, size := range [][2]int{{1280, 800}, {720, 520}} {
							image := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, d) }, size[0], size[1])
							image.SetLocale(language)
							image.Frame()
							label := locales.Text(nativeObjectActionLabel(action))
							if stage == "form" && !image.HasText(label+" · "+object.Catalog+" · "+object.Name) {
								t.Fatal("localized original target missing", language)
							}
							if stage == "preview" {
								if e := image.Click(locales.Text("复制完整对象预览")); e != nil || image.Clipboard() != nativeObjectPreviewText(d.nativeObjects.preview) {
									t.Fatal("original preview clipboard", e)
								}
								image.Frame()
							}
							if stage == "receipt" || stage == "verification" {
								if e := image.Click(locales.Text("复制完整核验证据")); e != nil || image.Clipboard() != nativeObjectEvidence(d.nativeObjects) {
									t.Fatal("original evidence clipboard", e)
								}
								image.Frame()
							}

							filename := "management172-ui-" + action + "-" + mode + "-" + language + "-" + stage
							if size[0] == 720 {
								filename += "-720"
							} else {
								filename += "-1280"
							}
							file, e := os.Create(filepath.Join(f.Evidence, filename+".png"))
							if e != nil {
								t.Fatal(e)
							}
							e = png.Encode(file, image.Image())
							file.Close()
							if e != nil {
								t.Fatal(e)
							}
						}
					}
				}
				if action == "rename_collection" {
					form := s.NativeObjectManagementForm(d)
					form.Destination = "renamed"
					if !s.SetNativeObjectManagementForm(d, form) {
						t.Fatal("form")
					}
				}
				s.Load(d, services.Invalidate, false)
				if d.loading {
					t.Fatal("restore performed native I/O")
				}
				capture("form")
				s.ReadNativeObjectManagement(d, services.Invalidate)
				wait()
				if d.err != "" || d.nativeObjects.snapshot.ObjectID == "" {
					t.Fatal("native object info", d.err)
				}
				if e := s.PrepareNativeObjectManagement(d); e != nil {
					t.Fatal(e)
				}
				if s.CanSubmitNativeObjectManagement(d) {
					t.Fatal("confirmation omitted")
				}
				s.SetNativeObjectConfirmation(d, object.Name, true, true)
				if !s.CanSubmitNativeObjectManagement(d) {
					t.Fatal("confirmation rejected")
				}
				originalPreview := nativeObjectPreviewText(d.nativeObjects.preview)
				if !strings.Contains(originalPreview, `"dbName": "`+db+`"`) {
					t.Fatal("native request not readable")
				}
				capture("preview")
				s.SubmitNativeObjectManagement(d, services)
				if next == nil || !s.NativeObjectManagementGuardPending(d) || writes.Load() != 0 {
					t.Fatal("guard did not suspend")
				}
				abandonedNext := next
				s.CancelNativeObjectManagementGuard(d)
				abandonedNext(services)
				if d.loading || writes.Load() != 0 {
					t.Fatal("canceled continuation submitted")
				}
				s.SubmitNativeObjectManagement(d, services)
				if next == nil {
					t.Fatal("guard")
				}
				next(services)
				current.ProfileID = 173
				var nativeAck []byte
				select {
				case nativeAck = <-observed:
				case <-time.After(20 * time.Second):
					t.Fatal("native operation not received")
				}
				// Wait for the private worker completion while leaving it parked.
				until := time.Now().Add(10 * time.Second)
				for len(d.nativeObjects.results) == 0 {
					if time.Now().After(until) {
						t.Fatal("worker acknowledgement")
					}
					time.Sleep(time.Millisecond)
				}
				s.Consume(services)
				if !d.loading || len(events) != 0 {
					t.Fatal("completion consumed by foreign profile")
				}
				current.ProfileID = 172
				activeDocument = 17202
				s.Consume(services)
				if !d.loading || len(events) != 0 {
					t.Fatal("inactive original document consumed")
				}
				activeDocument = 17201
				wait()
				result := s.NativeObjectManagementResult(d)
				state := "completed"
				if mode == "unknown" {
					state = "unknown"
				}
				if result.State != state || result.Preview.Object != object || len(events) != 1 || events[0].Object != object || events[0].Generation != 1 {
					t.Fatal("original completion lost", result.State)
				}
				if originalPreview != nativeObjectPreviewText(result.Preview) {
					t.Fatal("host mutated original preview")
				}
				capture("receipt")
				s.VerifyNativeObjectManagement(d, services.Invalidate)
				wait()
				verified := s.NativeObjectManagementResult(d)
				if verified.State != state || !verified.HasVerification || !verified.Matched || !bytes.Equal(verified.Receipt.Body, result.Receipt.Body) {
					t.Fatal("verification replaced receipt", verified.State)
				}
				capture("verification")
				s.SubmitNativeObjectManagement(d, services)
				s.ReadNativeObjectManagement(d, services.Invalidate)
				if writes.Load() != 1 || d.loading {
					t.Fatal("replayed operation")
				}
				if !s.GuardDesignLeave(d, nil) {
					t.Fatal("evidence silently discarded")
				}
				capture("leave")
				evidence := map[string]any{"object": object, "preview": json.RawMessage(originalPreview), "result": result, "verification": verified, "native_original_response": json.RawMessage(nativeAck), "writes": writes.Load(), "parked_original_profile": true, "parked_original_document": true, "guard_no_dispatch": true, "cancel_guard_revokes_continuation": true, "native_desktop": false}
				raw, e := json.MarshalIndent(evidence, "", "  ")
				if e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(filepath.Join(f.Evidence, "management172-ui-"+action+"-"+mode+".json"), raw, 0600); e != nil {
					t.Fatal(e)
				}
				s.Close(d)
				s.Close(d)
				if d.nativeObjects != nil || !d.closed {
					t.Fatal("close retained management caches")
				}
			})
		}
	}
}
