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
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// A gateway forwards original requests to native Milvus and only alters delivery
// of its real acknowledgements. No fabricated database response is accepted.
func TestMilvusObjectManagementNativeFaults(t *testing.T) {
	f := managementFixture(t)
	target := f.Targets[0]
	cfg := f.config(target.Mode, target.Endpoint)
	admin := deploymentReady(t, cfg, f.Password)
	pem, e := os.ReadFile(f.CA)
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		t.Fatal("CA")
	}
	for _, action := range []string{"rename_collection", "drop_collection", "drop_database"} {
		for _, mode := range []string{"loss", "partial", "cancel", "document_close", "session_close", "business", "after_preflight_recreate"} {
			if action == "drop_collection" && mode == "business" {
				mode = "missing_database"
			}
			t.Run(action+"_"+mode, func(t *testing.T) {
				db := "fault172_" + action + "_" + mode
				nativeCall(t, admin, "databases/create", map[string]any{"dbName": db})
				if action != "drop_database" {
					createCollection(t, admin, db, "source")
				}
				transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "milvus.fixture", MinVersion: tls.VersionTLS12}}
				defer transport.CloseIdleConnections()
				client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
				observed := make(chan []byte, 1)
				release := make(chan struct{})
				var writes atomic.Int32
				var interference []Receipt
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					input, e := io.ReadAll(io.LimitReader(r.Body, RequestLimit))
					if e != nil {
						http.Error(w, "input", 502)
						return
					}
					mutation := strings.HasSuffix(r.URL.Path, "/drop") || strings.HasSuffix(r.URL.Path, "/rename")
					if mutation {
						writes.Add(1)
						interference, e = managementNativeInterference(r.Context(), admin, db, action, mode)
						if e != nil {
							http.Error(w, "native interference failed", 502)
							return
						}
					}
					req, e := http.NewRequestWithContext(r.Context(), r.Method, target.Endpoint+r.URL.RequestURI(), bytes.NewReader(input))
					if e != nil {
						http.Error(w, "request", 502)
						return
					}
					req.Header.Set("Authorization", r.Header.Get("Authorization"))
					req.Header.Set("Content-Type", "application/json")
					response, e := client.Do(req)
					if e != nil {
						http.Error(w, "upstream", 502)
						return
					}
					defer response.Body.Close()
					raw, e := io.ReadAll(io.LimitReader(response.Body, ResponseLimit))
					if e != nil {
						http.Error(w, "response", 502)
						return
					}
					if mutation {
						observed <- bytes.Clone(raw)
						switch mode {
						case "loss":
							connection, _, e := w.(http.Hijacker).Hijack()
							if e == nil {
								connection.Close()
							}
							return
						case "partial":
							w.Header().Set("Content-Type", "application/json")
							w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
							w.WriteHeader(response.StatusCode)
							w.Write(raw[:len(raw)/2])
							return
						case "cancel", "document_close", "session_close":
							select {
							case <-release:
							case <-r.Context().Done():
								return
							}
						}
					}
					w.Header().Set("Content-Type", response.Header.Get("Content-Type"))
					w.WriteHeader(response.StatusCode)
					w.Write(raw)
				}))
				defer server.Close()
				defer close(release)
				config := cfg
				config.Endpoint = server.URL
				config.TLSMode = "disable"
				config.CAFile = ""
				config.ServerName = ""
				s := scopedSession(t, 172, config, f.Password)
				o := s.Namespace(db).Object("table", "source")
				if action == "drop_database" {
					o = s.Namespace(db).Object("database", db)
				}
				l := managementLease(t, s, o)
				destination := ""
				if action == "rename_collection" {
					destination = "renamed"
				}
				p := managementPrepare(t, l, action, destination)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				type completion struct {
					Result contract.ObjectManagementResult
					Err    error
				}
				done := make(chan completion, 1)
				go func() { r, e := l.Submit(ctx, p, managementConfirm(l)); done <- completion{r, e} }()
				var raw []byte
				select {
				case raw = <-observed:
				case <-time.After(20 * time.Second):
					t.Fatal("native mutation not observed")
				}
				var native map[string]any
				if decode(raw, &native) != nil {
					t.Fatal("native receipt")
				}
				if mode == "business" {
					if native["code"] == json.Number("0") {
						t.Fatal("native rejection expected")
					}
				} else if native["code"] != json.Number("0") {
					t.Fatal("native mutation failed", native)
				}
				closed := make(chan error, 1)
				switch mode {
				case "cancel":
					cancel()
					closed <- nil
				case "document_close":
					go func() { closed <- l.Close() }()
				case "session_close":
					go func() { closed <- s.Close() }()
				default:
					closed <- nil
				}
				var completionResult completion
				select {
				case completionResult = <-done:
				case <-time.After(10 * time.Second):
					t.Fatal("original executor did not acknowledge")
				}
				select {
				case e := <-closed:
					if e != nil {
						t.Fatal(e)
					}
				case <-time.After(10 * time.Second):
					t.Fatal("close did not wait for executor")
				}
				result := completionResult.Result
				if mode == "after_preflight_recreate" || mode == "missing_database" {
					if completionResult.Err != nil || result.State != "completed" || !result.ReceiptConfirmed || !result.Preview.NonAtomicName {
						t.Fatal("native by-name completion", result, completionResult.Err)
					}
				} else if mode == "business" {
					if completionResult.Err == nil || result.State != "rejected" || result.ReceiptConfirmed || !result.Receipt.ResponseComplete || !bytes.Equal(raw, result.Receipt.Body) {
						t.Fatal("native rejection lost", result, completionResult.Err)
					}
				} else if completionResult.Err == nil || result.State != "unknown" || result.ReceiptConfirmed || !result.Receipt.OutcomeUnknown {
					t.Fatal("missing ack became completion", result, completionResult.Err)
				}
				if mode == "after_preflight_recreate" {
					if len(interference) != 3 {
						t.Fatal("missing native replacement evidence")
					}
					envelope, e := envelope(interference[2].Body)
					if e != nil {
						t.Fatal(e)
					}
					var fields map[string]json.RawMessage
					if decode(envelope["data"], &fields) != nil {
						t.Fatal("replacement metadata")
					}
					key := "collectionID"
					original := p.Preview().Before.ObjectID
					if action == "drop_database" {
						key = "dbID"
						original = p.Preview().Before.DatabaseID
					}
					id, e := unsigned(fields[key], 64)
					if e != nil || strconv.FormatUint(id, 10) == original {
						t.Fatal("replacement incarnation not established", e)
					}
				}

				var verified contract.ObjectManagementResult
				if mode != "document_close" && mode != "session_close" {
					verified, e = l.Verify(t.Context())
					if e != nil || !verified.HasVerification || verified.State != result.State || !reflect.DeepEqual(verified.Receipt, result.Receipt) {
						t.Fatal("read replaced original ack", e)
					}
					if mode == "after_preflight_recreate" && action == "rename_collection" && verified.Matched {
						t.Fatal("replacement identity falsely matched original")
					}
					if mode != "business" && mode != "after_preflight_recreate" && mode != "missing_database" && !verified.Matched {
						t.Fatal("native effect not observed")
					}
					if _, e = l.Submit(t.Context(), p, managementConfirm(l)); !errors.Is(e, contract.ErrObjectManagementSettled) {
						t.Fatal("replay", e)
					}
				} else if _, e = l.Submit(t.Context(), p, managementConfirm(l)); !errors.Is(e, contract.ErrRevoked) {
					t.Fatal("closed lease usable", e)
				}
				if writes.Load() != 1 {
					t.Fatal("native write replay")
				}
				deploymentEvidence(t, f, "management172-fault-"+action+"-"+mode, map[string]any{"result": result, "verification": verified, "native_original_response": json.RawMessage(raw), "writes": writes.Load(), "no_replay": true, "interference": interference})
			})
		}
	}
}

func managementNativeInterference(ctx context.Context, c *Client, db, action, mode string) ([]Receipt, error) {
	var requests []Request
	add := func(op string, body map[string]any) { requests = append(requests, request(op, body)) }
	create := func(name string) {
		add("collections/create", map[string]any{"dbName": db, "collectionName": name, "dimension": 2, "metricType": "COSINE", "idType": "Int64", "autoID": false, "params": map[string]any{"consistencyLevel": "Strong"}})
	}
	if mode == "business" || mode == "missing_database" {
		switch action {
		case "rename_collection":
			create("renamed")
		case "drop_database":
			create("racing_member")
		case "drop_collection":
			add("collections/drop", map[string]any{"dbName": db, "collectionName": "source"})
			add("databases/drop", map[string]any{"dbName": db})
		}
	}
	if mode == "after_preflight_recreate" {
		if action == "drop_database" {
			add("databases/drop", map[string]any{"dbName": db})
			add("databases/create", map[string]any{"dbName": db})
			add("databases/describe", map[string]any{"dbName": db})
		} else {
			add("collections/drop", map[string]any{"dbName": db, "collectionName": "source"})
			create("source")
			add("collections/describe", map[string]any{"dbName": db, "collectionName": "source"})
		}
	}
	var receipts []Receipt
	for _, request := range requests {
		r, e := c.Do(ctx, request)
		receipts = append(receipts, r)
		if e != nil {
			return receipts, e
		}
	}
	return receipts, nil
}
