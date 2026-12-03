package milvus

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// Observe via the standard HTTP client, independently of adapter metadata,
// mutation execution and verification. Native responses remain unmodified.
func TestMilvusObjectManagementIndependentReadback(t *testing.T) {
	f := managementFixture(t)
	pem, e := os.ReadFile(f.CA)
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		t.Fatal("CA")
	}
	for _, target := range f.Targets {
		mode := "tls"
		if target.Mode == 2 {
			mode = "mtls"
		}
		policy := &tls.Config{RootCAs: roots, ServerName: "milvus.fixture", MinVersion: tls.VersionTLS12}
		if target.Mode == 2 {
			pair, e := tls.LoadX509KeyPair(f.ClientCert, f.ClientKey)
			if e != nil {
				t.Fatal(e)
			}
			policy.Certificates = []tls.Certificate{pair}
		}
		transport := &http.Transport{TLSClientConfig: policy}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
		requests := []map[string]any{}
		call := func(label, op string, body map[string]any) map[string]any {
			t.Helper()
			input, e := json.Marshal(body)
			if e != nil {
				t.Fatal(e)
			}
			request, e := http.NewRequestWithContext(t.Context(), "POST", target.Endpoint+"/v2/vectordb/"+op, bytes.NewReader(input))
			if e != nil {
				t.Fatal(e)
			}
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", "Bearer root:"+f.Password)
			response, e := client.Do(request)
			if e != nil {
				t.Fatal(e)
			}
			raw, e := io.ReadAll(io.LimitReader(response.Body, ResponseLimit))
			response.Body.Close()
			if e != nil || response.StatusCode != 200 || response.TLS == nil || len(response.TLS.VerifiedChains) == 0 {
				t.Fatal("verified native HTTPS readback", e)
			}
			var value map[string]any
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.UseNumber()
			if decoder.Decode(&value) != nil {
				t.Fatal("independent JSON")
			}
			requests = append(requests, map[string]any{"label": label, "operation": op, "request": body, "status": response.StatusCode, "verified_chains": len(response.TLS.VerifiedChains), "tls_version": response.TLS.Version, "raw": json.RawMessage(raw)})
			return value
		}
		code := func(value map[string]any, want string) {
			t.Helper()
			if value["code"] != json.Number(want) {
				t.Fatal("native code", value["code"], "want", want)
			}
		}
		readResult := func(label string, fault bool) contract.ObjectManagementResult {
			t.Helper()
			raw, e := os.ReadFile(filepath.Join(f.Evidence, label+".json"))
			if e != nil {
				t.Fatal(e)
			}
			var result contract.ObjectManagementResult
			if fault {
				var wrapper struct {
					Result contract.ObjectManagementResult
				}
				if json.Unmarshal(raw, &wrapper) != nil {
					t.Fatal("result")
				}
				result = wrapper.Result
			} else if json.Unmarshal(raw, &result) != nil {
				t.Fatal("result")
			}
			return result
		}
		for _, action := range []string{"rename_collection", "drop_collection", "drop_database"} {
			label := "management172-" + mode + "-" + action
			result := readResult(label, false)
			db := result.Preview.Object.Catalog
			body := map[string]any{"dbName": db, "collectionName": "source"}
			if action == "drop_database" {
				code(call(label, "databases/describe", map[string]any{"dbName": db}), "800")
				continue
			}
			code(call(label, "collections/describe", body), "100")
			if action == "rename_collection" {
				body["collectionName"] = "renamed"
				value := call(label, "collections/describe", body)
				code(value, "0")
				if value["data"].(map[string]any)["collectionID"] != json.Number(result.Preview.Before.ObjectID) {
					t.Fatal("native renamed identity")
				}
				body["filter"] = ""
				body["limit"] = 10
				body["outputFields"] = []string{"*"}
				body["consistencyLevel"] = "Strong"
				value = call(label, "entities/query", body)
				code(value, "0")
				rows := value["data"].([]any)
				if len(rows) != 1 {
					t.Fatal("native rows")
				}
				row := rows[0].(map[string]any)
				if row["id"] != json.Number("9007199254740993") || row["title"] != "original" {
					t.Fatal("original renamed data")
				}
			}
		}
		if mode == "tls" {
			for _, action := range []string{"rename_collection", "drop_collection", "drop_database"} {
				for _, fault := range []string{"loss", "partial", "cancel", "document_close", "session_close", "business", "after_preflight_recreate"} {
					if action == "drop_collection" && fault == "business" {
						fault = "missing_database"
					}
					label := "management172-fault-" + action + "-" + fault
					result := readResult(label, true)
					db := result.Preview.Object.Catalog
					database := call(label, "databases/describe", map[string]any{"dbName": db})
					if action == "drop_database" && fault != "business" || action == "drop_collection" && fault == "missing_database" {
						code(database, "800")
						continue
					}
					code(database, "0")
					if action == "drop_database" {
						value := call(label, "collections/list", map[string]any{"dbName": db})
						code(value, "0")
						rows := value["data"].([]any)
						if len(rows) != 1 || rows[0] != "racing_member" {
							t.Fatal("native rejected database still nonempty")
						}
						continue
					}
					source := call(label, "collections/describe", map[string]any{"dbName": db, "collectionName": "source"})
					if fault == "business" {
						code(source, "0")
					} else {
						code(source, "100")
					}
					if action == "rename_collection" {
						dest := call(label, "collections/describe", map[string]any{"dbName": db, "collectionName": "renamed"})
						code(dest, "0")
						id, ok := dest["data"].(map[string]any)["collectionID"].(json.Number)
						if !ok {
							t.Fatal("native numeric ID")
						}
						if _, e := strconv.ParseUint(id.String(), 10, 64); e != nil {
							t.Fatal(e)
						}
						if fault == "after_preflight_recreate" || fault == "business" {
							if id.String() == result.Preview.Before.ObjectID {
								t.Fatal("replacement reused original ID")
							}
						} else if id.String() != result.Preview.Before.ObjectID {
							t.Fatal("lost ack changed original ID")
						}
					}
				}
			}
		}

		if mode == "tls" && os.Getenv("NYADB_MILVUS_MANAGEMENT_UI_IT") == "1" {
			for _, action := range []string{"rename_collection", "drop_collection", "drop_database"} {
				for _, outcome := range []string{"complete", "unknown"} {
					label := "management172-ui-" + action + "-" + outcome
					result := readResult(label, true)
					db := result.Preview.Object.Catalog
					if action == "drop_database" {
						code(call(label, "databases/describe", map[string]any{"dbName": db}), "800")
						continue
					}
					body := map[string]any{"dbName": db, "collectionName": "original"}
					code(call(label, "collections/describe", body), "100")
					if action == "rename_collection" {
						body["collectionName"] = "renamed"
						value := call(label, "collections/describe", body)
						code(value, "0")
						if value["data"].(map[string]any)["collectionID"] != json.Number(result.Preview.Before.ObjectID) {
							t.Fatal("UI original identity")
						}
						body["filter"] = ""
						body["limit"] = 10
						body["outputFields"] = []string{"*"}
						body["consistencyLevel"] = "Strong"
						value = call(label, "entities/query", body)
						code(value, "0")
						rows := value["data"].([]any)
						if len(rows) != 1 {
							t.Fatal("UI native row count")
						}
						row := rows[0].(map[string]any)
						if row["id"] != json.Number("9007199254740993") || row["title"] != "kept" {
							t.Fatal("UI original data lost")
						}
					}
				}
			}
		}
		deploymentEvidence(t, f, "management172-independent-"+mode, requests)
	}
}
