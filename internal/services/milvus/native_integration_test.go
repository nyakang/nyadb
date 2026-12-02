package milvus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
)

type nativeFixture struct {
	Version                                                string
	Endpoint, Anonymous, Gateway, TLS, MutualTLS           string
	Password, CA, ClientCert, ClientKey, WrongCA, Evidence string
}

func fixture(t *testing.T) nativeFixture {
	t.Helper()
	if os.Getenv("NYADB_MILVUS_IT") != "1" {
		t.Skip("owned real Milvus fixture required")
	}
	raw, err := os.ReadFile(os.Getenv("NYADB_MILVUS_FIXTURE"))
	if err != nil {
		t.Fatal(err)
	}
	var f nativeFixture
	if json.Unmarshal(raw, &f) != nil || f.Endpoint == "" || f.Evidence == "" {
		t.Fatal("invalid native fixture")
	}
	return f
}
func (f nativeFixture) config(endpoint string) connections.MilvusConfig {
	return connections.MilvusConfig{Endpoint: endpoint, Username: "root", Database: "default", RequestTimeoutSeconds: 20}
}
func nativeOpen(t *testing.T, cfg connections.MilvusConfig, secret string) *Client {
	t.Helper()
	c, e := Open(context.Background(), cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(c.Close)
	return c
}
func evidence(t *testing.T, f nativeFixture, name string, v any) {
	t.Helper()
	raw, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.Evidence, name+".json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
func request(operation string, v any) Request {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return Request{Method: "POST", Path: "/v2/vectordb/" + operation, Body: b}
}
func nativeCall(t *testing.T, c *Client, op string, v any) Receipt {
	t.Helper()
	r, e := c.Do(context.Background(), request(op, v))
	if e != nil {
		t.Fatalf("%s: %v, body=%s", op, e, r.Body)
	}
	if !r.Submitted || !r.ResponseComplete || r.WriteOutcomeUnknown {
		t.Fatalf("invalid complete receipt for %s", op)
	}
	return r
}
func nativeRows(t *testing.T, r Receipt) []map[string]any {
	t.Helper()
	body, e := envelope(r.Body)
	if e != nil {
		t.Fatal(e)
	}
	var rows []map[string]any
	if decode(body["data"], &rows) != nil {
		t.Fatal("not entity rows")
	}
	return rows
}
func createCollection(t *testing.T, c *Client, db, name string) {
	t.Helper()
	nativeCall(t, c, "collections/create", map[string]any{"dbName": db, "collectionName": name, "dimension": 2, "metricType": "COSINE", "idType": "Int64", "autoID": false, "params": map[string]any{"consistencyLevel": "Strong"}})
}

func TestMilvusNativeAuthenticationMetadataAndExactValues(t *testing.T) {
	f := fixture(t)
	for _, mode := range []string{"direct", "prefix", "anonymous"} {
		t.Run(mode, func(t *testing.T) {
			cfg := f.config(f.Endpoint)
			secret := f.Password
			if mode == "prefix" {
				cfg.Endpoint = f.Gateway + "/prefix"
				cfg.Username = " root "
				cfg.Database = " default "
			}
			if mode == "anonymous" {
				cfg.Endpoint = f.Gateway + "/anonymous"
				cfg.Username = ""
				secret = "intentionally ignored"
			}
			c := nativeOpen(t, cfg, secret)
			db := "native162_" + mode
			nativeCall(t, c, "databases/create", map[string]any{"dbName": db})
			namedConfig := cfg
			namedConfig.Database = db
			nativeOpen(t, namedConfig, secret)
			list, receipt, e := c.Databases(context.Background())
			if e != nil || !list.Complete || !slices.Contains(list.Names, db) {
				t.Fatalf("namespaces: %+v %v", list, e)
			}
			createCollection(t, c, db, "typed")
			collection, description, e := c.Collection(context.Background(), db, "typed")
			if e != nil || collection.NativeID == "" || len(collection.Fields) != 2 {
				t.Fatalf("description: %+v %v", collection, e)
			}
			if !collection.Fields[0].PrimaryKey || collection.Fields[1].Dimension != 2 {
				t.Fatalf("native fields: %+v", collection.Fields)
			}
			rows := []any{map[string]any{"id": json.Number("9007199254740993"), "vector": []float64{1, 0}, "title": "中文 / quoted \"value\"", "nested": map[string]any{"big": json.Number("9007199254740993")}, "nullable": nil}, map[string]any{"id": 7, "vector": []float64{0, 1}, "title": "second", "flag": true}}
			insert := nativeCall(t, c, "entities/insert", map[string]any{"dbName": db, "collectionName": "typed", "data": rows})
			query := map[string]any{"dbName": db, "collectionName": "typed", "filter": "", "limit": 100, "outputFields": []string{"*"}, "consistencyLevel": "Strong"}
			read := nativeCall(t, c, "entities/query", query)
			actual := nativeRows(t, read)
			if len(actual) != 2 {
				t.Fatalf("row count %d", len(actual))
			}
			var large map[string]any
			for _, row := range actual {
				if row["id"] == json.Number("9007199254740993") {
					large = row
				}
			}
			if large == nil {
				t.Fatal("native Int64 primary key precision lost")
			}
			nativeNested, ok := large["nested"].(map[string]any)["big"].(json.Number)
			if !ok {
				t.Fatal("native JSON number was not preserved as a number")
			}
			projection, e := Project(read)
			if e != nil || len(projection.Rows) != 2 {
				t.Fatalf("projection: %v", e)
			}
			for i, column := range projection.Columns {
				if column != "nested" {
					continue
				}
				found := false
				for _, row := range projection.Rows {
					if value, ok := row[i].(map[string]any); ok {
						found = value["big"] == nativeNested
					}
				}
				if !found {
					t.Fatal("projection changed the server's nested JSON number")
				}
			}
			before := read.Clone()
			if !reflect.DeepEqual(read, before) {
				t.Fatal("receipt mutated")
			}
			query["filter"] = "id == 7"
			filtered := nativeCall(t, c, "entities/query", query)
			if got := nativeRows(t, filtered); len(got) != 1 || got[0]["id"] != json.Number("7") {
				t.Fatal("filter")
			}
			query["filter"] = ""
			query["offset"] = 1
			query["limit"] = 1
			if len(nativeRows(t, nativeCall(t, c, "entities/query", query))) != 1 {
				t.Fatal("page")
			}
			count := nativeCall(t, c, "entities/query", map[string]any{"dbName": db, "collectionName": "typed", "filter": "", "outputFields": []string{"count(*)"}, "consistencyLevel": "Strong"})
			if nativeRows(t, count)[0]["count(*)"] != json.Number("2") {
				t.Fatal("count")
			}
			get := nativeCall(t, c, "entities/get", map[string]any{"dbName": db, "collectionName": "typed", "id": []int{7}, "outputFields": []string{"*"}})
			if len(nativeRows(t, get)) != 1 {
				t.Fatal("get")
			}
			search := nativeCall(t, c, "entities/search", map[string]any{"dbName": db, "collectionName": "typed", "data": [][]float64{{1, 0}}, "limit": 2, "outputFields": []string{"*"}, "consistencyLevel": "Strong"})
			if len(nativeRows(t, search)) != 2 {
				t.Fatal("search")
			}
			nativeCall(t, c, "entities/upsert", map[string]any{"dbName": db, "collectionName": "typed", "data": []any{map[string]any{"id": 7, "vector": []float64{.5, .5}, "title": "updated"}}})
			query["filter"] = "id == 7"
			delete(query, "offset")
			updated := nativeCall(t, c, "entities/query", query)
			if nativeRows(t, updated)[0]["title"] != "updated" {
				t.Fatal("upsert readback")
			}
			nativeCall(t, c, "entities/delete", map[string]any{"dbName": db, "collectionName": "typed", "filter": "id == 7"})
			deleted := nativeCall(t, c, "entities/query", query)
			if len(nativeRows(t, deleted)) != 0 {
				t.Fatal("delete readback")
			}
			createCollection(t, c, "default", "typed")
			other, _, e := c.Collection(context.Background(), "default", "typed")
			if e != nil || other.NativeID == collection.NativeID {
				t.Fatal("namespace identity")
			}
			nativeCall(t, c, "collections/drop", map[string]any{"dbName": "default", "collectionName": "typed"})
			nativeCall(t, c, "collections/rename", map[string]any{"dbName": db, "collectionName": "typed", "newCollectionName": "renamed"})
			renamed, _, e := c.Collection(context.Background(), db, "renamed")
			if e != nil || renamed.NativeID != collection.NativeID {
				t.Fatal("rename identity")
			}
			nativeCall(t, c, "collections/drop", map[string]any{"dbName": db, "collectionName": "renamed"})
			createCollection(t, c, db, "typed")
			recreated, _, e := c.Collection(context.Background(), db, "typed")
			if e != nil || recreated.NativeID == collection.NativeID {
				t.Fatal("recreated identity")
			}
			restored := nativeCall(t, c, "entities/insert", map[string]any{"dbName": db, "collectionName": "typed", "data": rows})
			evidence(t, f, "native162-"+mode, map[string]any{"restored": restored, "native_nested_big": nativeNested, "input_nested_big": json.Number("9007199254740993"), "namespaces": list, "namespace_receipt": receipt, "collection": collection, "description": description, "insert": insert, "read": read, "projection": projection, "get": get, "search": search, "count": count, "updated": updated, "deleted": deleted, "renamed": renamed, "recreated": recreated, "other": other})
		})
	}
	for _, mode := range []string{"wrong-password", "empty-user", "empty-password", "wrong-db"} {
		t.Run(mode, func(t *testing.T) {
			cfg := f.config(f.Endpoint)
			secret := f.Password
			switch mode {
			case "wrong-password":
				secret = "incorrect"
			case "empty-user":
				cfg.Username = ""
			case "empty-password":
				secret = ""
			case "wrong-db":
				cfg.Database = "missing162"
			}
			c, e := Open(context.Background(), cfg, secret)
			if e == nil {
				c.Close()
				t.Fatal("native rejection missing")
			}
		})
	}
}

func TestMilvusNativeOriginalReceiptLossCancellationAndClose(t *testing.T) {
	f := fixture(t)
	for _, mode := range []string{"loss", "partial", "cancel", "close", "readloss", "timeout", "redirect"} {
		t.Run(mode, func(t *testing.T) {
			cfg := f.config(f.Gateway + "/prefix")
			if mode == "timeout" {
				cfg.RequestTimeoutSeconds = 1
			}
			c := nativeOpen(t, cfg, f.Password)
			name := "fault162_" + mode
			createCollection(t, c, "default", name)
			original := request("entities/upsert", map[string]any{"dbName": "default", "collectionName": name, "data": []any{map[string]any{"id": 17, "vector": []float64{1, 0}, "title": "original"}}})
			if mode == "readloss" {
				nativeCall(t, c, "entities/upsert", map[string]any{"dbName": "default", "collectionName": name, "data": []any{map[string]any{"id": 17, "vector": []float64{1, 0}}}})
				original = request("entities/query", map[string]any{"dbName": "default", "collectionName": name, "filter": "", "limit": 100, "outputFields": []string{"*"}, "consistencyLevel": "Strong"})
			}
			captured := original.Clone()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type result struct {
				r Receipt
				e error
			}
			done := make(chan result, 1)
			go func() { r, e := c.Do(ctx, original); done <- result{r, e} }()
			deadline := time.Now().Add(15 * time.Second)
			for {
				if _, e := os.Stat(filepath.Join(f.Evidence, "fault-started-"+mode+".json")); e == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("native write barrier timeout")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if mode == "cancel" || mode == "close" {
				busy, e := c.Do(context.Background(), request("collections/list", map[string]any{"dbName": "default"}))
				if !errors.Is(e, ErrBusy) || busy.Submitted {
					t.Fatal("busy original executor not excluded")
				}
				if mode == "cancel" {
					cancel()
				} else {
					c.Close()
				}
			}
			var out result
			select {
			case out = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("executor failed to acknowledge interruption")
			}
			var redirected *HTTPError
			interrupted := errors.Is(out.e, ErrRetired)
			if mode == "redirect" {
				interrupted = errors.As(out.e, &redirected) && redirected.Status == 307
			}
			if !interrupted || !out.r.Submitted || out.r.ResponseComplete != (mode == "redirect") || out.r.WriteOutcomeUnknown != (mode != "readloss") || c.Alive() {
				t.Fatalf("original outcome: %+v %v", out.r, out.e)
			}
			if !reflect.DeepEqual(out.r.Request, captured) {
				t.Fatal("original request changed")
			}
			if e := os.WriteFile(filepath.Join(f.Evidence, "fault-release-"+mode), nil, 0600); e != nil {
				t.Fatal(e)
			}
			replay, e := c.Do(context.Background(), captured)
			if !errors.Is(e, ErrRetired) || replay.Submitted {
				t.Fatal("original request replayed")
			}
			originalOutcome := out.r.Clone()
			fresh := nativeOpen(t, f.config(f.Endpoint), f.Password)
			read := nativeCall(t, fresh, "entities/query", map[string]any{"dbName": "default", "collectionName": name, "filter": "id == 17", "limit": 100, "outputFields": []string{"*"}, "consistencyLevel": "Strong"})
			if len(nativeRows(t, read)) != 1 {
				t.Fatal("native write not independently visible")
			}
			evidence(t, f, "fault162-"+mode, map[string]any{"original": out.r, "later_read": read, "replay_submitted": replay.Submitted, "read_does_not_replace_original": reflect.DeepEqual(out.r, originalOutcome)})
		})
	}
}

func TestMilvusNativeTLSCapturedTrustAndAuthentication(t *testing.T) {
	f := fixture(t)
	for _, mode := range []string{"verified", "encrypted-only", "mutual", "wrong-ca", "hostname", "missing-ca", "missing-client", "wrong-client-key", "captured-ca"} {
		t.Run(mode, func(t *testing.T) {
			cfg := f.config(f.TLS + "/prefix")
			cfg.TLSMode = "verify-full"
			cfg.CAFile = f.CA
			cfg.ServerName = "milvus.fixture"
			negative := false
			switch mode {
			case "encrypted-only":
				cfg.TLSMode = "require"
				cfg.CAFile = ""
				cfg.ServerName = ""
			case "mutual":
				cfg.Endpoint = f.MutualTLS + "/prefix"
				cfg.ClientCertFile = f.ClientCert
				cfg.ClientKeyFile = f.ClientKey
			case "wrong-ca":
				cfg.CAFile = f.WrongCA
				negative = true
			case "hostname":
				cfg.ServerName = "wrong.fixture"
				negative = true
			case "missing-ca":
				cfg.CAFile = ""
				negative = true
			case "missing-client":
				cfg.Endpoint = f.MutualTLS + "/prefix"
				negative = true
			case "wrong-client-key":
				cfg.ClientCertFile = f.ClientCert
				cfg.ClientKeyFile = f.CA
				negative = true
			}
			c, e := Open(context.Background(), cfg, f.Password)
			if negative {
				if e == nil {
					c.Close()
					t.Fatal("TLS rejection missing")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			if mode == "captured-ca" {
				original, e := os.ReadFile(f.CA)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(f.CA, []byte("invalid changed CA"), 0600); e != nil {
					t.Fatal(e)
				}
				defer os.WriteFile(f.CA, original, 0600)
				other, e := Open(context.Background(), cfg, f.Password)
				if e == nil {
					other.Close()
					t.Fatal("new client ignored changed CA")
				}
			}
			list, r, e := c.Databases(context.Background())
			if e != nil || !list.Complete || !slices.Contains(list.Names, "default") {
				t.Fatalf("TLS read: %v", e)
			}
			evidence(t, f, "tls162-"+mode, map[string]any{"list": list, "receipt": r, "binding": c.securityBinding})
		})
	}
}

func TestMilvusNativeErrorsRequestsAndBounds(t *testing.T) {
	f := fixture(t)
	cfg := f.config(f.Endpoint)
	c := nativeOpen(t, cfg, f.Password)
	r, e := c.Do(context.Background(), request("collections/describe", map[string]any{"dbName": "default", "collectionName": "absent162"}))
	var business *BusinessError
	if !errors.As(e, &business) || business.Code == 0 || !r.ResponseComplete || r.WriteOutcomeUnknown || !c.Alive() {
		t.Fatalf("business receipt: %+v %v", r, e)
	}
	if _, e := Project(r); !errors.As(e, &business) {
		t.Fatal("error projected as successful rows")
	}
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		t.Run(method, func(t *testing.T) {
			client := nativeOpen(t, cfg, f.Password)
			parsed, e := ParseRequest(method + " /v2/vectordb/collections/list\n{}")
			if e != nil {
				t.Fatal(e)
			}
			r, e := client.Do(context.Background(), parsed)
			var h *HTTPError
			if !errors.As(e, &h) || !r.ResponseComplete || r.Status != 404 {
				t.Fatalf("native unsupported method %s: %+v %v", method, r, e)
			}
			evidence(t, f, "method162-"+method, r)
		})
	}
	fallbackClient := nativeOpen(t, f.config(f.Gateway+"/listloss"), f.Password)
	fallback, fallbackReceipt, fallbackErr := fallbackClient.Databases(context.Background())
	if !errors.Is(fallbackErr, ErrRetired) || fallback.Complete || !reflect.DeepEqual(fallback.Names, []string{"default"}) || fallbackReceipt.ResponseComplete {
		t.Fatal("fallback concealed native failure")
	}
	evidence(t, f, "fallback162", map[string]any{"list": fallback, "receipt": fallbackReceipt})
	failedWriteClient := nativeOpen(t, cfg, f.Password)
	failedWrite, writeErr := failedWriteClient.Do(context.Background(), request("entities/upsert", map[string]any{"dbName": "default", "collectionName": "absent162", "data": []any{map[string]any{"id": 1, "vector": []int{1, 0}}}}))
	if !errors.As(writeErr, &business) || !failedWrite.ResponseComplete || !failedWrite.WriteOutcomeUnknown || failedWriteClient.Alive() {
		t.Fatal("native write error receipt not retained conservatively")
	}
	replay, replayErr := failedWriteClient.Do(context.Background(), failedWrite.Request)
	if !errors.Is(replayErr, ErrRetired) || replay.Submitted {
		t.Fatal("failed original write replayed")
	}
	evidence(t, f, "writeerror162", failedWrite)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	unsubmitted, e := c.Do(ctx, request("databases/create", map[string]any{"dbName": "cancelled162"}))
	if !errors.Is(e, context.Canceled) || unsubmitted.Submitted {
		t.Fatal("canceled request submitted")
	}
	for _, source := range []string{"POST https://example.invalid/\n{}", "POST //example.invalid/\n{}", "POST /v2/../admin\n{}", "POST /v2/%2e%2e/admin\n{}", "POST /v2/test extra\n{}", "POST /v2/test\n{"} {
		if _, e := ParseRequest(source); e == nil {
			t.Fatal("invalid original route accepted")
		}
	}
	tooLarge := Request{Method: "POST", Path: "/v2/vectordb/entities/upsert", Body: bytes.Repeat([]byte(" "), RequestLimit+1)}
	out, e := c.Do(context.Background(), tooLarge)
	if !errors.Is(e, ErrBounds) || out.Submitted {
		t.Fatal("oversized request submitted")
	}
	createCollection(t, c, "default", "shorthand162")
	nativeCall(t, c, "entities/insert", map[string]any{"dbName": "default", "collectionName": "shorthand162", "data": []any{map[string]any{"id": 1, "vector": []float64{1, 0}}}})
	parsed, e := ParseRequest("shorthand162")
	if e != nil || !ReadOnly(parsed) {
		t.Fatal("collection shorthand")
	}
	read, e := c.Do(context.Background(), parsed)
	if e != nil || len(nativeRows(t, read)) != 1 {
		t.Fatal("shorthand native read")
	}
	// Native large responses exercise the bound without fabricating a reply.
	createCollection(t, c, "default", "bounds162")
	for start := 0; start < 650; start += 50 {
		rows := make([]any, 50)
		for i := range rows {
			rows[i] = map[string]any{"id": start + i, "vector": []float64{1, 0}, "payload": strings.Repeat("x", 28000)}
		}
		nativeCall(t, c, "entities/insert", map[string]any{"dbName": "default", "collectionName": "bounds162", "data": rows})
	}
	bounded, e := c.Do(context.Background(), request("entities/query", map[string]any{"dbName": "default", "collectionName": "bounds162", "filter": "", "limit": 1000, "outputFields": []string{"*"}, "consistencyLevel": "Strong"}))
	if !errors.Is(e, ErrRetired) || bounded.ResponseComplete || len(bounded.Body) != ResponseLimit || bounded.WriteOutcomeUnknown {
		t.Fatalf("native response bound: %d %v", len(bounded.Body), e)
	}
	bounded.Body = nil
	evidence(t, f, "bounds162", map[string]any{"receipt_without_body": bounded, "retained_prefix_bytes": ResponseLimit, "native_rows": 650, "read_only": true})
	evidence(t, f, "errors162", map[string]any{"native_business_error": r, "cancelled_submitted": unsubmitted.Submitted, "oversize_submitted": out.Submitted, "shorthand": read})
}
