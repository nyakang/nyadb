package milvus

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type forgedManagementRecovery struct{ object contract.ObjectRef }

func (e forgedManagementRecovery) Object() contract.ObjectRef { return e.object }

func TestMilvusObjectManagementRecoveryBindingsNative(t *testing.T) {
	if os.Getenv("NYADB_MILVUS_MANAGEMENT_RECOVERY_IT") != "1" {
		t.Skip("owned native recovery fixture required")
	}
	f := managementFixture(t)
	for _, target := range f.Targets {
		mode := "tls"
		if target.Mode == 2 {
			mode = "mtls"
		}
		cfg := f.config(target.Mode, target.Endpoint)
		admin := deploymentReady(t, cfg, f.Password)
		const db = "recovery173_binding"
		const user = "recovery173_binding_user"
		nativeCall(t, admin, "databases/create", map[string]any{"dbName": db})
		createCollection(t, admin, db, "source")
		nativeCall(t, admin, "users/create", map[string]any{"userName": user, "password": f.Password + "a"})
		nativeCall(t, admin, "users/grant_role", map[string]any{"userName": user, "roleName": "admin"})
		cfg.Database = db
		s := scopedSession(t, 173, cfg, f.Password)
		o := s.Namespace(db).Object("table", "source")
		l := managementLease(t, s, o)
		original, e := l.Submit(t.Context(), managementPrepare(t, l, "drop_collection", ""), managementConfirm(l))
		if e != nil || original.State != "completed" || original.Recovery == nil {
			t.Fatal("original", e)
		}
		s.Close()
		rows := []map[string]any{}
		for _, variant := range []string{"original", "default_database", "endpoint_alias", "tls_policy", "principal"} {
			t.Run(mode+"_"+variant, func(t *testing.T) {
				currentConfig, password := cfg, f.Password
				switch variant {
				case "default_database":
					currentConfig.Database = "default"
				case "endpoint_alias":
					currentConfig.Endpoint = strings.Replace(cfg.Endpoint, "127.0.0.1", "localhost", 1)
				case "tls_policy":
					currentConfig.TLSMode, currentConfig.CAFile, currentConfig.ServerName = "require", "", ""
				case "principal":
					currentConfig.Username, password = user, f.Password+"a"
				}
				// Each alternative must itself connect to the actual native server;
				// failure to connect is not evidence that recovery rejected a binding.
				deploymentReady(t, currentConfig, password)
				current := scopedSession(t, 173, currentConfig, password)
				v, err := current.RecoverObjectManagement(original.Recovery)
				accepted := variant == "original" || variant == "default_database"
				if !accepted {
					if !errors.Is(err, contract.ErrRevoked) || v != nil {
						t.Fatal("changed identity accepted", err)
					}
					rows = append(rows, map[string]any{"variant": variant, "native_connection_opened": true, "recovery_rejected": true})
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				defer v.Close()
				verified, err := v.Verify(t.Context())
				if err != nil || !verified.Matched || verified.Snapshot.Object != o || verified.Snapshot.DatabaseID != original.Preview.Before.DatabaseID {
					t.Fatal("original qualified target", err)
				}
				rows = append(rows, map[string]any{"variant": variant, "native_connection_opened": true, "recovery_rejected": false, "verification": verified})
			})
		}
		// The actual original name is absent independently of every verifier.
		policy, _, e := loadTLS(cfg)
		if e != nil {
			t.Fatal(e)
		}
		transport := &http.Transport{TLSClientConfig: policy}
		client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
		body, _ := json.Marshal(map[string]any{"dbName": db, "collectionName": "source"})
		req, e := http.NewRequestWithContext(t.Context(), "POST", target.Endpoint+"/v2/vectordb/collections/describe", bytes.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Authorization", "Bearer root:"+f.Password)
		req.Header.Set("Content-Type", "application/json")
		res, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		readback, e := io.ReadAll(io.LimitReader(res.Body, ResponseLimit))
		res.Body.Close()
		transport.CloseIdleConnections()
		var record struct{ Code int }
		if e != nil || res.StatusCode != 200 || res.TLS == nil || len(res.TLS.VerifiedChains) == 0 || json.Unmarshal(readback, &record) != nil || record.Code != 100 {
			t.Fatal("independent original target", e)
		}
		deploymentEvidence(t, f, "management173-bindings-"+mode, map[string]any{"original": original, "variants": rows, "independent_readback": json.RawMessage(readback), "verified_chains": len(res.TLS.VerifiedChains)})
	}
}

func TestMilvusObjectManagementRecoveryNative(t *testing.T) {
	if os.Getenv("NYADB_MILVUS_MANAGEMENT_RECOVERY_IT") != "1" {
		t.Skip("owned native recovery fixture required")
	}
	f := managementFixture(t)
	for _, target := range f.Targets {
		mode := "tls"
		if target.Mode == 2 {
			mode = "mtls"
		}
		cfg := f.config(target.Mode, target.Endpoint)
		admin := deploymentReady(t, cfg, f.Password)
		policy, _, e := loadTLS(cfg)
		if e != nil {
			t.Fatal(e)
		}
		transport := &http.Transport{TLSClientConfig: policy}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
		for _, action := range []string{"rename_collection", "drop_collection", "drop_database"} {
			modes := []string{"complete", "unknown", "recreated"}
			if action != "drop_collection" {
				modes = append(modes, "rejected")
			}
			for _, scenario := range modes {
				t.Run(mode+"_"+action+"_"+scenario, func(t *testing.T) {
					db := "recovery173_" + action + "_" + scenario
					nativeCall(t, admin, "databases/create", map[string]any{"dbName": db})
					if action != "drop_database" {
						createCollection(t, admin, db, "source")
					}
					var calls, writes atomic.Int32
					observed := make(chan json.RawMessage, 1)
					proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						calls.Add(1)
						input, e := io.ReadAll(io.LimitReader(r.Body, RequestLimit))
						if e != nil {
							http.Error(w, "input", 502)
							return
						}
						mutation := strings.HasSuffix(r.URL.Path, "/rename") || strings.HasSuffix(r.URL.Path, "/drop")
						if mutation {
							writes.Add(1)
							if scenario == "rejected" {
								// Actual native collision/nonempty rejection after final preflight.
								name := "blocker"
								if action == "rename_collection" {
									name = "renamed"
								}
								_, e = admin.Do(r.Context(), request("collections/create", map[string]any{"dbName": db, "collectionName": name, "dimension": 2, "metricType": "COSINE", "idType": "Int64", "autoID": false}))
								if e != nil {
									http.Error(w, "native rejection setup", 502)
									return
								}
							}
						}
						req, e := http.NewRequestWithContext(r.Context(), r.Method, target.Endpoint+r.URL.RequestURI(), bytes.NewReader(input))
						if e != nil {
							http.Error(w, "request", 502)
							return
						}
						req.Header.Set("Authorization", r.Header.Get("Authorization"))
						req.Header.Set("Content-Type", "application/json")
						res, e := client.Do(req)
						if e != nil {
							http.Error(w, "native transport", 502)
							return
						}
						defer res.Body.Close()
						body, e := io.ReadAll(io.LimitReader(res.Body, ResponseLimit))
						if e != nil || res.TLS == nil || len(res.TLS.VerifiedChains) == 0 {
							http.Error(w, "native reply", 502)
							return
						}
						if mutation {
							observed <- bytes.Clone(body)
							if scenario == "unknown" {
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
					originalConfig := cfg
					originalConfig.Endpoint, originalConfig.TLSMode = proxy.URL, "disable"
					originalConfig.CAFile, originalConfig.ServerName, originalConfig.ClientCertFile, originalConfig.ClientKeyFile = "", "", "", ""
					originalConfig.Database = db
					s := scopedSession(t, 173, originalConfig, f.Password)
					o := s.Namespace(db).Object("table", "source")
					if action == "drop_database" {
						o = s.Namespace(db).Object("database", db)
					}
					l := managementLease(t, s, o)
					destination := ""
					if action == "rename_collection" {
						destination = "renamed"
					}
					plan := managementPrepare(t, l, action, destination)
					original, e := l.Submit(t.Context(), plan, managementConfirm(l))
					expected := "completed"
					if scenario == "unknown" {
						expected = "unknown"
					}
					if scenario == "rejected" {
						expected = "rejected"
					}
					if original.State != expected || original.Recovery == nil || original.Recovery.Object() != o {
						t.Fatal("original recovery authority", original.State, e)
					}
					if (e == nil) != (expected == "completed") {
						t.Fatal("original native error", e)
					}
					var nativeResponse json.RawMessage
					select {
					case nativeResponse = <-observed:
					case <-time.After(5 * time.Second):
						t.Fatal("missing original native response")
					}
					if e = l.Close(); e != nil {
						t.Fatal(e)
					}
					if e = s.Close(); e != nil {
						t.Fatal(e)
					}
					if scenario == "recreated" {
						if action == "drop_database" {
							nativeCall(t, admin, "databases/create", map[string]any{"dbName": db})
						} else {
							createCollection(t, admin, db, "source")
						}
					}
					currentConfig := originalConfig
					currentConfig.Database = "default" // Explicit user change; original dbName stays immutable.
					current := scopedSession(t, 173, currentConfig, f.Password)
					foreign := scopedSession(t, 174, currentConfig, f.Password)
					before := calls.Load()
					if _, e = foreign.RecoverObjectManagement(original.Recovery); !errors.Is(e, contract.ErrRevoked) {
						t.Fatal("foreign profile", e)
					}
					if _, e = current.RecoverObjectManagement(forgedManagementRecovery{o}); !errors.Is(e, contract.ErrRevoked) {
						t.Fatal("forged authority", e)
					}
					verifier, e := current.RecoverObjectManagement(original.Recovery)
					if e != nil {
						t.Fatal(e)
					}
					defer verifier.Close()
					if _, ok := any(verifier).(contract.ObjectManagementLease); ok {
						t.Fatal("recovery exposed mutation")
					}
					if calls.Load() != before || writes.Load() != 1 {
						t.Fatal("recovery performed network I/O or replayed")
					}
					unchanged := original.Clone()
					verified, e := verifier.Verify(t.Context())
					if e != nil || verified.Generation != current.Generation() || verified.Snapshot.Object != o {
						t.Fatal("explicit verification", e)
					}
					matched := scenario != "recreated" && scenario != "rejected"
					if verified.Matched != matched || !reflect.DeepEqual(original, unchanged) || writes.Load() != 1 {
						t.Fatal("recovery replaced receipt or replayed", verified.Matched)
					}
					if scenario == "recreated" {
						if action == "drop_database" && verified.Snapshot.DatabaseID == original.Preview.Before.DatabaseID {
							t.Fatal("database incarnation unchanged")
						}
						if action != "drop_database" && verified.Snapshot.ObjectID == original.Preview.Before.ObjectID {
							t.Fatal("collection incarnation unchanged")
						}
					}
					// Independent stdlib HTTPS readback, separate from adapter verification.
					op := "collections/describe"
					body := map[string]any{"dbName": db, "collectionName": "source"}
					if action == "drop_database" {
						op = "databases/describe"
						delete(body, "collectionName")
					}
					b, _ := json.Marshal(body)
					req, e := http.NewRequestWithContext(t.Context(), "POST", target.Endpoint+"/v2/vectordb/"+op, bytes.NewReader(b))
					if e != nil {
						t.Fatal(e)
					}
					req.Header.Set("Authorization", "Bearer root:"+f.Password)
					req.Header.Set("Content-Type", "application/json")
					response, e := client.Do(req)
					if e != nil {
						t.Fatal(e)
					}
					readback, e := io.ReadAll(io.LimitReader(response.Body, ResponseLimit))
					response.Body.Close()
					if e != nil || response.StatusCode != 200 || response.TLS == nil || len(response.TLS.VerifiedChains) == 0 {
						t.Fatal("independent TLS", e)
					}
					var record struct {
						Code int
						Data struct{ CollectionID, DbID json.Number }
					}
					if json.Unmarshal(readback, &record) != nil {
						t.Fatal("independent native JSON")
					}
					if matched {
						code := 100
						if action == "drop_database" {
							code = 800
						}
						if record.Code != code {
							t.Fatal("original name still present", record.Code)
						}
					} else {
						id := record.Data.CollectionID.String()
						observedID := verified.Snapshot.ObjectID
						if action == "drop_database" {
							id = record.Data.DbID.String()
							observedID = verified.Snapshot.DatabaseID
						}
						if record.Code != 0 || id != observedID {
							t.Fatal("independent incarnation", record.Code, id, observedID)
						}
					}
					if e = current.Close(); e != nil {
						t.Fatal(e)
					}
					if _, e = verifier.Verify(t.Context()); !errors.Is(e, contract.ErrRevoked) {
						t.Fatal("closed verifier", e)
					}
					deploymentEvidence(t, f, "management173-recovery-"+mode+"-"+action+"-"+scenario, map[string]any{"original": original, "verification": verified, "native_original_response": nativeResponse, "independent_readback": json.RawMessage(readback), "verified_chains": len(response.TLS.VerifiedChains), "recovery_requests": 0, "writes": writes.Load(), "original_unchanged": reflect.DeepEqual(original, unchanged), "read_only": true, "foreign_profile_rejected": true, "forged_evidence_rejected": true})
				})
			}
		}
	}
}
