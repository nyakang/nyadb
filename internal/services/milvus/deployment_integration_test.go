package milvus

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

type deploymentFixture struct {
	Version, Password, CA, WrongCA, ClientCert, ClientKey, Evidence string
	Targets                                                         []struct {
		Mode     int
		Endpoint string
	}
}

func deployment(t *testing.T) deploymentFixture {
	t.Helper()
	if os.Getenv("NYADB_MILVUS_DEPLOYMENT_IT") != "1" {
		t.Skip("owned native TLS/external-etcd fixture required")
	}
	raw, e := os.ReadFile(os.Getenv("NYADB_MILVUS_DEPLOYMENT_FIXTURE"))
	if e != nil {
		t.Fatal(e)
	}
	var f deploymentFixture
	if json.Unmarshal(raw, &f) != nil || len(f.Targets) != 2 || f.Evidence == "" {
		t.Fatal("invalid deployment fixture")
	}
	return f
}
func (f deploymentFixture) config(mode int, endpoint string) connections.MilvusConfig {
	c := connections.MilvusConfig{Endpoint: endpoint, Username: "root", Database: "default", TLSMode: "verify-full", CAFile: f.CA, ServerName: "milvus.fixture", ConnectTimeoutSeconds: 3, RequestTimeoutSeconds: 5}
	if mode == 2 {
		c.ClientCertFile = f.ClientCert
		c.ClientKeyFile = f.ClientKey
	}
	return c
}
func deploymentEvidence(t *testing.T, f deploymentFixture, name string, v any) {
	t.Helper()
	raw, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.Evidence, name+".json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
func deploymentReady(t *testing.T, cfg connections.MilvusConfig, password string) *Client {
	t.Helper()
	deadline := time.Now().Add(120 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		c, e := Open(ctx, cfg, password)
		cancel()
		if e == nil {
			t.Cleanup(c.Close)
			return c
		}
		if time.Now().After(deadline) {
			t.Fatal("native Go TLS readiness", e)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
func TestMilvusDeploymentNativeTLSAndSecondaryUser(t *testing.T) {
	f := deployment(t)
	ctx := context.Background()
	for _, target := range f.Targets {
		name := "tls"
		if target.Mode == 2 {
			name = "mtls"
		}
		t.Run(name, func(t *testing.T) {
			cfg := f.config(target.Mode, target.Endpoint)
			admin := deploymentReady(t, cfg, f.Password)
			nativeCall(t, admin, "databases/create", map[string]any{"dbName": "deployment165"})
			createCollection(t, admin, "deployment165", "rows")
			inserted := nativeCall(t, admin, "entities/insert", map[string]any{"dbName": "deployment165", "collectionName": "rows", "data": []any{map[string]any{"id": json.Number("9007199254740993"), "vector": []int{1, 0}, "title": "original"}, map[string]any{"id": 17, "vector": []int{0, 1}, "title": "delete"}}})
			updated := nativeCall(t, admin, "entities/upsert", map[string]any{"dbName": "deployment165", "collectionName": "rows", "data": []any{map[string]any{"id": json.Number("9007199254740993"), "vector": []int{1, 0}, "title": "updated; 猫\nnext"}}})
			deleted := nativeCall(t, admin, "entities/delete", map[string]any{"dbName": "deployment165", "collectionName": "rows", "filter": "id == 17"})
			nativeCall(t, admin, "users/create", map[string]any{"userName": "deployment165_user", "password": f.Password + "a"})
			nativeCall(t, admin, "users/grant_role", map[string]any{"userName": "deployment165_user", "roleName": "admin"})
			named := cfg
			named.Database = "deployment165"
			named.Username = "  deployment165_user  "
			deploymentSecondaryReady(t, f, name, named)
			session, e := OpenScopedSession(ctx, 165, named, f.Password+"a")
			if e != nil {
				t.Fatal("native external-etcd secondary user", e)
			}
			defer session.Close()
			namespaces, e := session.Namespaces(ctx)
			if e != nil {
				t.Fatal(e)
			}
			objects, e := session.Browse(ctx, session.Namespace("deployment165"))
			if e != nil || len(objects) != 1 {
				t.Fatal("secondary-user metadata", e)
			}
			structure, e := session.TableMetadata(ctx, objects[0].Ref)
			if e != nil || structure.Incarnation == "" {
				t.Fatal("secondary-user schema", e)
			}
			l, e := session.ReserveQuery(16501)
			if e != nil {
				t.Fatal(e)
			}
			defer l.Release()
			source := sourceFor("entities/query", map[string]any{"dbName": "deployment165", "collectionName": "rows", "filter": "", "limit": 10, "outputFields": []string{"*"}, "consistencyLevel": "Strong"})
			result, e := l.Execute(ctx, "wrong_tree_selection", source)
			if e != nil || len(result.Sets[0].Rows) != 1 {
				t.Fatal("secondary-user native query", e)
			}
			exact := false
			for i, c := range result.Sets[0].Columns {
				if c.Name == "id" {
					exact = result.Sets[0].Rows[0][i].Kind == contract.Integer && result.Sets[0].Rows[0][i].Text == "9007199254740993"
				}
			}
			if !exact {
				t.Fatal("large native id rounded")
			}
			cases := []string{"valid", "encrypted-only", "wrong-ca", "wrong-name", "missing-ca", "wrong-password", "missing-auth", "bad-client-key", "captured-files"}
			if target.Mode == 2 {
				cases = append(cases, "missing-client")
			}
			for _, variant := range cases {
				t.Run(variant, func(t *testing.T) {
					c, secret, negative := cfg, f.Password, false
					switch variant {
					case "encrypted-only":
						c.TLSMode = "require"
						c.CAFile = ""
						c.ServerName = ""
					case "wrong-ca":
						c.CAFile = f.WrongCA
						negative = true
					case "wrong-name":
						c.ServerName = "wrong.fixture"
						negative = true
					case "missing-ca":
						c.CAFile = ""
						negative = true
					case "wrong-password":
						secret += "wrong"
						negative = true
					case "missing-auth":
						c.Username = ""
						secret = ""
						negative = true
					case "bad-client-key":
						c.ClientCertFile = f.ClientCert
						c.ClientKeyFile = f.CA
						negative = true
					case "missing-client":
						c.ClientCertFile = ""
						c.ClientKeyFile = ""
						negative = true
					}
					if variant == "captured-files" {
						private := t.TempDir()
						original := map[string][]byte{}
						for _, field := range []*string{&c.CAFile, &c.ClientCertFile, &c.ClientKeyFile} {
							if *field == "" {
								continue
							}
							raw, e := os.ReadFile(*field)
							if e != nil {
								t.Fatal(e)
							}
							path := filepath.Join(private, filepath.Base(*field))
							if e = os.WriteFile(path, raw, 0600); e != nil {
								t.Fatal(e)
							}
							*field = path
							original[path] = raw
						}
						bound, e := OpenScopedSession(ctx, 166, c, secret)
						if e != nil {
							t.Fatal(e)
						}
						defer bound.Close()
						for path := range original {
							if e = os.WriteFile(path, []byte("changed invalid certificate"), 0600); e != nil {
								t.Fatal(e)
							}
						}
						fresh, e := OpenScopedSession(ctx, 166, c, secret)
						if e == nil {
							fresh.Close()
							t.Fatal("fresh session ignored changed certificate contents")
						}
						lease, e := bound.ReserveQuery(16601)
						if e != nil {
							t.Fatal(e)
						}
						defer lease.Release()
						if e = lease.Preconnect(ctx); e != nil {
							t.Fatal("captured native TLS lost", e)
						}
						out, e := lease.Execute(ctx, "", source)
						if e != nil || len(out.Sets[0].Rows) != 1 {
							t.Fatal("captured native TLS request", e)
						}
						if _, e = bound.Namespaces(ctx); e != nil {
							t.Fatal("captured native TLS metadata", e)
						}
						deploymentEvidence(t, f, name+"-captured-files", out)
						return
					}
					client, e := Open(ctx, c, secret)
					if negative {
						if e == nil {
							client.Close()
							t.Fatal("native rejection missing", variant)
						}
						if variant == "wrong-ca" || variant == "wrong-name" || variant == "missing-ca" {
							if !errors.Is(e, ErrTLSVerification) {
								t.Fatal("unclassified native certificate rejection", e)
							}
						}
						if variant == "wrong-password" || variant == "missing-auth" {
							var business *BusinessError
							var httpError *HTTPError
							if !errors.As(e, &business) && !errors.As(e, &httpError) {
								t.Fatal("auth rejection was not native HTTP/business response", e)
							}
						}
						deploymentEvidence(t, f, name+"-"+variant, map[string]any{"rejected": true, "error": e.Error()})
						return
					}
					if e != nil {
						t.Fatal(e)
					}
					defer client.Close()
					list, receipt, e := client.Databases(ctx)
					if e != nil || !list.Complete {
						t.Fatal("native TLS database list", e)
					}
					deploymentEvidence(t, f, name+"-"+variant, map[string]any{"list": list, "receipt": receipt})
				})
			}
			deploymentEvidence(t, f, name+"-native", map[string]any{"insert": inserted, "update": updated, "delete": deleted, "secondary_user_namespaces": namespaces, "secondary_user_objects": objects, "secondary_user_structure": structure, "secondary_user_result": result, "native_tls": true, "external_etcd": true})
		})
	}
}

// This separate invocation reads native HTTP directly without calling any
// production client/session/parser/projection code. Its transport and decoder
// are independently configured from the owned deployment fixture.
func TestMilvusDeploymentIndependentReadback(t *testing.T) {
	f := deployment(t)
	for _, target := range f.Targets {
		name := "tls"
		if target.Mode == 2 {
			name = "mtls"
		}
		t.Run(name, func(t *testing.T) {
			ca, e := os.ReadFile(f.CA)
			if e != nil {
				t.Fatal(e)
			}
			roots := x509.NewCertPool()
			if !roots.AppendCertsFromPEM(ca) {
				t.Fatal("independent CA")
			}
			policy := &tls.Config{RootCAs: roots, ServerName: "milvus.fixture", MinVersion: tls.VersionTLS12}
			if target.Mode == 2 {
				cert, e := tls.LoadX509KeyPair(f.ClientCert, f.ClientKey)
				if e != nil {
					t.Fatal(e)
				}
				policy.Certificates = []tls.Certificate{cert}
			}
			tr := &http.Transport{TLSClientConfig: policy}
			defer tr.CloseIdleConnections()
			client := &http.Client{Transport: tr, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			results := map[string]any{}
			for _, op := range []string{"databases/list", "collections/list", "entities/query"} {
				body := []byte(`{}`)
				if op == "collections/list" {
					body = []byte(`{"dbName":"deployment165"}`)
				}
				if op == "entities/query" {
					body = []byte(`{"dbName":"deployment165","collectionName":"rows","filter":"","limit":10,"outputFields":["*"],"consistencyLevel":"Strong"}`)
				}
				req, e := http.NewRequest("POST", target.Endpoint+"/v2/vectordb/"+op, bytes.NewReader(body))
				if e != nil {
					t.Fatal(e)
				}
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer deployment165_user:"+f.Password+"a")
				response, e := client.Do(req)
				if e != nil {
					t.Fatal(e)
				}
				raw, e := io.ReadAll(io.LimitReader(response.Body, 1<<20))
				response.Body.Close()
				if e != nil || response.StatusCode != 200 {
					t.Fatal("independent native response", e)
				}
				decoder := json.NewDecoder(bytes.NewReader(raw))
				decoder.UseNumber()
				var value map[string]any
				if e = decoder.Decode(&value); e != nil {
					t.Fatal(e)
				}
				if value["code"] != json.Number("0") && value["code"] != json.Number("200") {
					t.Fatal("independent native business failure", value["code"])
				}
				if op == "entities/query" {
					rows, ok := value["data"].([]any)
					if !ok || len(rows) != 1 {
						t.Fatal("independent native rows")
					}
					row := rows[0].(map[string]any)
					if row["id"] != json.Number("9007199254740993") || row["title"] != "updated; 猫\nnext" || !reflect.DeepEqual(row["vector"], []any{json.Number("1"), json.Number("0")}) {
						t.Fatal("independent native final values", row)
					}
				}
				if op == "collections/list" && !reflect.DeepEqual(value["data"], []any{"rows"}) {
					t.Fatal("independent native collections")
				}
				if op == "databases/list" && !strings.Contains(string(raw), "deployment165") {
					t.Fatal("independent native namespaces")
				}
				results[op] = map[string]any{"status": response.StatusCode, "raw": json.RawMessage(raw), "tls_version": response.TLS.Version, "verified_chains": len(response.TLS.VerifiedChains)}
			}
			deploymentEvidence(t, f, name+"-independent-readback", results)
		})
	}
}

// Native role assignment can acknowledge before the proxy's role cache is
// updated. Probe only a read before the one-attempt session/operation tests;
// retain every native observation, including denied responses, in evidence.
func deploymentSecondaryReady(t *testing.T, f deploymentFixture, name string, cfg connections.MilvusConfig) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	observed := []map[string]any{}
	for {
		c, e := Open(t.Context(), cfg, f.Password+"a")
		var receipt Receipt
		if e == nil {
			receipt, e = c.native(t.Context(), "entities/query", map[string]any{"dbName": "deployment165", "collectionName": "rows", "filter": "", "limit": 1, "outputFields": []string{"id"}, "consistencyLevel": "Strong"})
			c.Close()
		}
		entry := map[string]any{"receipt": receipt}
		if e != nil {
			entry["error"] = e.Error()
		}
		observed = append(observed, entry)
		if e == nil {
			deploymentEvidence(t, f, name+"-secondary-ready", observed)
			return
		}
		if time.Now().After(deadline) {
			deploymentEvidence(t, f, name+"-secondary-ready", observed)
			t.Fatal("native secondary-role propagation did not settle", e)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
