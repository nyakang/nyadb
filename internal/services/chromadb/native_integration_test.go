package chromadb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func nativeConfig(t *testing.T, proxy bool) (connections.ChromaConfig, string, string) {
	t.Helper()
	if os.Getenv("NYADB_CHROMA_IT") != "1" {
		t.Skip("requires owned native ChromaDB fixture")
	}
	endpoint := os.Getenv("NYADB_CHROMA_ENDPOINT")
	if proxy {
		endpoint = os.Getenv("NYADB_CHROMA_FAULT_ENDPOINT")
	}
	directory := os.Getenv("NYADB_CHROMA_EVIDENCE")
	secret := os.Getenv("NYADB_CHROMA_TOKEN")
	if endpoint == "" || directory == "" || secret == "" {
		t.Fatal("incomplete native fixture")
	}
	return connections.ChromaConfig{Endpoint: endpoint, Auth: "token"}, secret, directory
}

func nativeOpen(t *testing.T, cfg connections.ChromaConfig, secret string) *Client {
	t.Helper()
	c, e := Open(context.Background(), cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(c.Close)
	return c
}
func nativeDo(t *testing.T, c *Client, method, path, body string) Receipt {
	t.Helper()
	r, e := c.Do(context.Background(), Request{Method: method, Path: path, Body: []byte(body)})
	if e != nil || !r.Submitted || !r.ResponseComplete || r.WriteOutcomeUnknown {
		t.Fatal("native request failed", method, path, e)
	}
	return r
}
func nativeCollection(t *testing.T, c *Client, name string) Collection {
	t.Helper()
	nativeDo(t, c, "POST", c.collectionsPath(), `{"name":"`+name+`"}`)
	v, _, e := c.Collection(context.Background(), name)
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func nativeEvidence(t *testing.T, dir, name string, value any) {
	t.Helper()
	raw, e := json.MarshalIndent(value, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, name), raw, 0600); e != nil {
		t.Fatal(e)
	}
}

func TestChromaNativeOriginalScopesRequestsAndExactReceipts(t *testing.T) {
	cfg, secret, dir := nativeConfig(t, false)
	c := nativeOpen(t, cfg, secret)
	if c.Version() != os.Getenv("NYADB_CHROMA_REPORTED_VERSION") {
		t.Fatal("original observed version changed", c.Version())
	}
	bad, err := Open(context.Background(), cfg, "wrong-native-token123")
	if os.Getenv("NYADB_CHROMA_AUTH_ENFORCED") == "1" {
		var httpErr *HTTPError
		if bad != nil {
			bad.Close()
		}
		if err == nil || !errors.As(err, &httpErr) || httpErr.Status != 403 && httpErr.Status != 401 {
			t.Fatal("native token auth did not reject", err)
		}
	} else {
		if err != nil || bad == nil {
			t.Fatal("reported fixture behavior changed", err)
		}
		bad.Close()
	}
	original := nativeCollection(t, c, "native123-main")
	r, err := c.Records(context.Background(), original, "add", json.RawMessage(`{"ids":["one","id-中文"],"embeddings":[[1,0],[0,1]],"documents":["original 中文😀","second"],"metadatas":[{"big":9007199254740993,"flag":true},{"tag":"second"}]}`))
	if err != nil || !r.ResponseComplete || r.WriteOutcomeUnknown {
		t.Fatal(err)
	}
	page, receipt, err := c.Collections(context.Background(), 0, 256)
	found := false
	for _, row := range page {
		if row.ID == original.ID && row.Name == original.Name && len(row.Original) > 0 {
			found = true
		}
	}
	if err != nil || !found {
		t.Fatal("original collection identity missing", err)
	}
	read, err := c.Records(context.Background(), original, "get", json.RawMessage(`{"include":["documents","metadatas","embeddings"],"limit":100}`))
	if err != nil || !bytes.Contains(read.Body, []byte("9007199254740993")) || !bytes.Contains(read.Body, []byte("original 中文")) {
		t.Fatal("native exact values lost", err)
	}
	var raw map[string]json.RawMessage
	if err = decode(read.Body, &raw); err != nil {
		t.Fatal(err)
	}
	var metadata []map[string]json.RawMessage
	var ids []string
	if decode(raw["ids"], &ids) != nil || len(ids) != 2 {
		t.Fatal("native IDs missing")
	}
	idx := 0
	if ids[0] != "one" {
		idx = 1
	}
	if decode(raw["metadatas"], &metadata) != nil || len(metadata) != 2 || string(metadata[idx]["big"]) != "9007199254740993" {
		t.Fatal("native number rounded")
	}
	query, err := c.Records(context.Background(), original, "query", json.RawMessage(`{"query_embeddings":[[1,0],[0,1]],"n_results":2,"include":["documents","metadatas","embeddings","distances"]}`))
	if err != nil {
		t.Fatal(err)
	}
	var results struct {
		IDs [][]string `json:"ids"`
	}
	if decode(query.Body, &results) != nil || len(results.IDs) != 2 || results.IDs[0][0] != "one" || results.IDs[1][0] != "id-中文" {
		t.Fatal("query groups lost")
	}
	r, err = c.Records(context.Background(), original, "update", json.RawMessage(`{"ids":["one"],"embeddings":[[1,0]],"documents":["edited 中文"],"metadatas":[{"big":9007199254740993}]}`))
	if err != nil || !r.ResponseComplete {
		t.Fatal(err)
	}
	upsert, err := c.Records(context.Background(), original, "upsert", json.RawMessage(`{"ids":["third"],"embeddings":[[0.5,0.5]],"documents":["third"]}`))
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := c.Records(context.Background(), original, "delete", json.RawMessage(`{"ids":["third"]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, request := range []Request{{Method: "GET", Path: "http://other.invalid/api/v2/version"}, {Method: "GET", Path: "/api/v2/%2e%2e/version"}, {Method: "POST", Path: c.collectionsPath(), Body: []byte(`{"broken":`)}} {
		out, e := c.Do(context.Background(), request)
		if e == nil || out.Submitted {
			t.Fatal("invalid request dispatched")
		}
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	out, err := c.Do(canceled, Request{Method: "POST", Path: c.collectionsPath(), Body: []byte(`{"name":"must-not-dispatch123"}`)})
	if !errors.Is(err, context.Canceled) || out.Submitted || !c.Alive() {
		t.Fatal("canceled preparation sent or retired original client", err)
	}
	_, failed, err := c.Collection(context.Background(), "missing-native123")
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || !failed.ResponseComplete || len(failed.Body) == 0 || !c.Alive() {
		t.Fatal("native read error lost receipt or retired original", err)
	}
	copy := query.Clone()
	copy.Body[0] = '!'
	if bytes.Equal(copy.Body, query.Body) {
		t.Fatal("receipt shares mutable bytes")
	}
	nativeDo(t, c, "POST", "/api/v2/tenants", `{"name":"native123tenant"}`)
	nativeDo(t, c, "POST", "/api/v2/tenants/native123tenant/databases", `{"name":"native123db"}`)
	scopedCfg := cfg
	scopedCfg.Tenant = "native123tenant"
	scopedCfg.Database = "native123db"
	scoped := nativeOpen(t, scopedCfg, secret)
	scopedOriginal := nativeCollection(t, scoped, "native123-main")
	if scopedOriginal.ID == original.ID {
		t.Fatal("foreign scope shared identity")
	}
	if out, e := scoped.Records(context.Background(), original, "get", json.RawMessage(`{}`)); e == nil || out.Submitted {
		t.Fatal("foreign original collection accepted")
	}
	nativeDo(t, c, "PUT", c.collectionsPath()+"/"+original.ID, `{"new_name":"native123-renamed"}`)
	renamed, _, err := c.Collection(context.Background(), "native123-renamed")
	if err != nil || renamed.ID != original.ID {
		t.Fatal("rename changed UUID", err)
	}
	r, err = c.Records(context.Background(), original, "get", json.RawMessage(`{"include":["documents","metadatas"]}`))
	if err != nil || !bytes.Contains(r.Body, []byte("edited 中文")) {
		t.Fatal("original UUID stopped identifying renamed collection", err)
	}
	old := nativeCollection(t, c, "native123-replaced")
	nativeDo(t, c, "DELETE", c.collectionsPath()+"/"+old.Name, "")
	replacement := nativeCollection(t, c, old.Name)
	if old.ID == replacement.ID {
		t.Fatal("native replacement reused UUID")
	}
	writer := nativeOpen(t, cfg, secret)
	rejected, err := writer.Records(context.Background(), old, "add", json.RawMessage(`{"ids":["stale-write"],"embeddings":[[1,0]]}`))
	if !errors.As(err, &httpErr) || !rejected.ResponseComplete || !rejected.WriteOutcomeUnknown || len(rejected.Body) == 0 || writer.Alive() {
		t.Fatal("stale original UUID substituted replacement or lost error receipt", err)
	}
	replacementRows, err := c.Records(context.Background(), replacement, "get", json.RawMessage(`{"include":["documents"]}`))
	var empty struct {
		IDs []string `json:"ids"`
	}
	if err != nil || decode(replacementRows.Body, &empty) != nil || len(empty.IDs) != 0 {
		t.Fatal("stale write reached same-name replacement", err)
	}
	nativeEvidence(t, dir, "native123-replacement.json", map[string]any{"original": old, "replacement": replacement, "rejected": rejected, "replacement_rows": replacementRows, "old_UUID_never_substituted": true})
	nativeEvidence(t, dir, "native123-receipts.json", map[string]any{"version": c.Version(), "collections": receipt, "get": read, "query": query, "upsert": upsert, "delete": deleted, "error": failed, "final": r, "original": original, "renamed": renamed, "foreign": scopedOriginal, "credential_enforcement_observed": os.Getenv("NYADB_CHROMA_AUTH_ENFORCED") == "1"})
}

func TestChromaNativeOriginalWriteLossCancellationAndExplicitRecovery(t *testing.T) {
	direct, secret, dir := nativeConfig(t, false)
	proxy, _, _ := nativeConfig(t, true)
	observer := nativeOpen(t, direct, secret)
	for _, mode := range []string{"loss", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			original := nativeCollection(t, observer, "native123-fault-"+mode)
			c := nativeOpen(t, proxy, secret)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type result struct {
				r Receipt
				e error
			}
			done := make(chan result, 1)
			go func() {
				r, e := c.Records(ctx, original, "add", json.RawMessage(`{"ids":["fault123-`+mode+`"],"embeddings":[[1,0]],"documents":["native acknowledged"]}`))
				done <- result{r, e}
			}()
			until := time.Now().Add(30 * time.Second)
			for {
				if _, e := os.Stat(filepath.Join(dir, "fault-"+mode+".json")); e == nil {
					break
				}
				if time.Now().After(until) {
					t.Fatal("original server did not acknowledge fault request")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if mode == "cancel" {
				cancel()
			}
			var out result
			select {
			case out = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("original HTTP executor did not acknowledge cancellation")
			}
			if !errors.Is(out.e, ErrRetired) || !out.r.Submitted || out.r.ResponseComplete || !out.r.WriteOutcomeUnknown || c.Alive() {
				t.Fatal("uncertain native write did not retire original client", out.r, out.e)
			}
			if later, e := c.Records(context.Background(), original, "add", json.RawMessage(`{"ids":["must-not-replay"],"embeddings":[[0,1]]}`)); !errors.Is(e, ErrRetired) || later.Submitted {
				t.Fatal("retired client replayed", e)
			}
			c.Close()
			recovered := nativeOpen(t, direct, secret)
			rows, e := recovered.Records(context.Background(), original, "get", json.RawMessage(`{"include":["documents"]}`))
			if e != nil {
				t.Fatal(e)
			}
			var records struct {
				IDs []string `json:"ids"`
			}
			if decode(rows.Body, &records) != nil || len(records.IDs) != 1 || records.IDs[0] != "fault123-"+mode {
				t.Fatal("explicit recovery replayed or lost original write")
			}
			nativeEvidence(t, dir, "native123-"+mode+".json", map[string]any{"uncertain": out.r, "recovered": rows, "original_executor_returned": true, "explicit_recovery_no_replay": true})
		})
	}
}
