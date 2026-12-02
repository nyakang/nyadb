package weaviate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func nativeConfig(t *testing.T) (connections.WeaviateConfig, string) {
	t.Helper()
	if os.Getenv("NYADB_WEAVIATE_IT") != "1" {
		t.Skip("owned native fixture required")
	}
	return connections.WeaviateConfig{Endpoint: os.Getenv("NYADB_WEAVIATE_ENDPOINT"), Auth: "token"}, os.Getenv("NYADB_WEAVIATE_TOKEN")
}
func nativeClient(t *testing.T) *Client {
	t.Helper()
	cfg, secret := nativeConfig(t)
	c, e := Open(context.Background(), cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(c.Close)
	return c
}
func rawBody(t *testing.T, v any) []byte {
	t.Helper()
	raw, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return raw
}
func nativeDo(t *testing.T, c *Client, method, path string, v any) Receipt {
	t.Helper()
	var raw []byte
	if v != nil {
		raw = rawBody(t, v)
	}
	r, e := c.Do(context.Background(), Request{Method: method, Path: path, Body: raw})
	if e != nil {
		t.Fatalf("%s %s: %v; status=%d body=%s", method, path, e, r.Status, r.Body)
	}
	return r
}
func evidence(t *testing.T, name string, v any) {
	t.Helper()
	if e := os.WriteFile(filepath.Join(os.Getenv("NYADB_WEAVIATE_EVIDENCE"), name), rawBody(t, v), 0600); e != nil {
		t.Fatal(e)
	}
}
func createClass(t *testing.T, c *Client, name string, extra map[string]any) {
	t.Helper()
	v := map[string]any{"class": name, "vectorizer": "none", "properties": []any{map[string]any{"name": "class", "dataType": []string{"text"}}, map[string]any{"name": "exact", "dataType": []string{"int"}}, map[string]any{"name": "text", "dataType": []string{"text"}}, map[string]any{"name": "nested", "dataType": []string{"object"}, "nestedProperties": []any{map[string]any{"name": "value", "dataType": []string{"text"}}}}}}
	for k, value := range extra {
		v[k] = value
	}
	if _, named := extra["vectorConfig"]; named {
		delete(v, "vectorizer")
	}
	nativeDo(t, c, "POST", "/v1/schema", v)
}
func projectedMap(t *testing.T, r Receipt) []map[string]any {
	t.Helper()
	p, e := Project(r)
	if e != nil {
		t.Fatal(e)
	}
	rows := make([]map[string]any, len(p.Rows))
	for i, row := range p.Rows {
		rows[i] = map[string]any{}
		for j, k := range p.Columns {
			rows[i][k] = row[j]
		}
	}
	return rows
}

func TestWeaviateNativeAuthenticationMetadataRESTAndGraphQL(t *testing.T) {
	cfg, secret := nativeConfig(t)
	for _, credential := range []string{"invalid-native-key", ""} {
		target := cfg
		if credential == "" {
			target.Auth = "none"
		}
		c, e := Open(context.Background(), target, credential)
		if e == nil || c != nil {
			t.Fatal("native authentication bypass", e)
		}
		if strings.Contains(e.Error(), secret) {
			t.Fatal("credential in error")
		}
	}
	anonymous, e := Open(context.Background(), connections.WeaviateConfig{Endpoint: os.Getenv("NYADB_WEAVIATE_ANONYMOUS_ENDPOINT")}, "")
	if e != nil {
		t.Fatal("native anonymous access", e)
	}
	defer anonymous.Close()
	if anonymous.Version() != os.Getenv("NYADB_WEAVIATE_VERSION") {
		t.Fatal(anonymous.Version())
	}
	c := nativeClient(t)
	if c.Version() != os.Getenv("NYADB_WEAVIATE_VERSION") {
		t.Fatal(c.Version())
	}
	createClass(t, c, "NativeObjects", nil)
	object := map[string]any{"class": "NativeObjects", "id": "00000000-0000-4000-8000-000000000001", "properties": map[string]any{"class": "property-class", "exact": int64(9007199254740993), "text": "猫😀; SELECT 1;", "nested": map[string]any{"value": "nested"}}, "vector": []float64{.1, .2, .3}}
	write := nativeDo(t, c, "POST", "/v1/objects", object)
	if !bytes.Contains(write.Request.Body, []byte("9007199254740993")) {
		t.Fatal("request precision lost")
	}
	items, receipt, e := c.Collections(context.Background())
	if e != nil || !slices.ContainsFunc(items, func(item Collection) bool { return item.Name == "NativeObjects" }) {
		t.Fatal(items, e)
	}
	detail, _, e := c.Collection(context.Background(), "NativeObjects")
	if e != nil || !bytes.Contains(detail.Schema, []byte("nestedProperties")) {
		t.Fatal(e)
	}
	page, e := c.Objects(context.Background(), "NativeObjects", "", 0, 100)
	if e != nil {
		t.Fatal(e)
	}
	rows := projectedMap(t, page)
	if len(rows) != 1 || rows[0]["class"] != "NativeObjects" {
		t.Fatal(rows)
	}
	props, ok := rows[0]["properties"].(map[string]any)
	if !ok || props["class"] != "property-class" || props["text"] != "猫😀; SELECT 1;" {
		t.Fatal(rows)
	}
	// The pinned servers themselves round the submitted int64 through float64.
	// Preserve their returned value and original request; never invent the input.
	if props["exact"] != json.Number("9007199254740992") {
		t.Fatal("native numeric behavior changed", props)
	}
	rawBefore := bytes.Clone(page.Body)
	props["exact"] = json.Number("1")
	if !bytes.Equal(page.Body, rawBefore) {
		t.Fatal("projection changed original receipt")
	}
	empty, e := c.Objects(context.Background(), "NativeObjects", "", 1, 1)
	if e != nil || len(projectedMap(t, empty)) != 0 {
		t.Fatal(e, string(empty.Body))
	}
	req, e := ParseRequest("NativeObjects")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = c.Do(context.Background(), req); e != nil {
		t.Fatal(e)
	}
	graphql := nativeDo(t, c, "POST", "/v1/graphql", map[string]any{"query": "{ Get { NativeObjects(nearVector: {vector: [0.1,0.2,0.3]}, limit: 1) { class text exact nested { value } _additional { id vector distance } } } }"})
	grows := projectedMap(t, graphql)
	if len(grows) != 1 || grows[0]["id"] != object["id"] || grows[0]["exact"] != nil {
		t.Fatal(grows)
	}
	aliases := nativeDo(t, c, "POST", "/v1/graphql", map[string]any{"query": "{ Get { left: NativeObjects { text } right: NativeObjects { class } } }"})
	if _, ok := projectedMap(t, aliases)[0]["data"]; !ok {
		t.Fatal("multiple aliases were discarded")
	}
	// PUT replaces one native object; DELETE returns a complete empty204 reply.
	object["id"] = "00000000-0000-4000-8000-000000000002"
	object["properties"] = map[string]any{"text": "replace-me"}
	nativeDo(t, c, "POST", "/v1/objects", object)
	object["properties"] = map[string]any{"text": "replaced"}
	nativeDo(t, c, "PUT", "/v1/objects/NativeObjects/00000000-0000-4000-8000-000000000002", object)
	deleted := nativeDo(t, c, "DELETE", "/v1/objects/NativeObjects/00000000-0000-4000-8000-000000000002", nil)
	if deleted.Status != 204 || !deleted.ResponseComplete {
		t.Fatal(deleted)
	}
	evidence(t, "native130-workflow.json", map[string]any{"version": c.Version(), "write": write, "schema": receipt, "page": page, "graphql": graphql, "aliases": aliases, "delete": deleted, "native_numeric_rounding_preserved": true})
}

func TestWeaviateNativeTenantIsolationAndNamedVectors(t *testing.T) {
	c := nativeClient(t)
	createClass(t, c, "TenantObjects", map[string]any{"multiTenancyConfig": map[string]any{"enabled": true}})
	nativeDo(t, c, "POST", "/v1/schema/TenantObjects/tenants", []any{map[string]any{"name": "tenantA"}, map[string]any{"name": "tenantB"}})
	for _, tenant := range []string{"tenantA", "tenantB"} {
		nativeDo(t, c, "POST", "/v1/objects", map[string]any{"class": "TenantObjects", "tenant": tenant, "id": "00000000-0000-4000-8000-000000000010", "properties": map[string]any{"text": tenant}, "vector": []int{1, 2, 3}})
	}
	var pages []Receipt
	for _, tenant := range []string{"tenantA", "tenantB"} {
		r, e := c.Objects(context.Background(), "TenantObjects", tenant, 0, 100)
		if e != nil {
			t.Fatal(e)
		}
		rows := projectedMap(t, r)
		if len(rows) != 1 || rows[0]["text"] != tenant {
			t.Fatal(rows)
		}
		pages = append(pages, r)
	}
	missing, e := c.Objects(context.Background(), "TenantObjects", "", 0, 100)
	if e == nil || missing.Status != 422 || !c.Alive() {
		t.Fatal("unqualified tenant read", e, missing.Status)
	}
	createClass(t, c, "NamedVectors", map[string]any{"vectorConfig": map[string]any{"titleVector": map[string]any{"vectorizer": map[string]any{"none": map[string]any{}}, "vectorIndexType": "hnsw"}}})
	nativeDo(t, c, "POST", "/v1/objects", map[string]any{"class": "NamedVectors", "id": "00000000-0000-4000-8000-000000000011", "properties": map[string]any{"text": "named vector"}, "vectors": map[string]any{"titleVector": []int{1, 2, 3}}})
	named := nativeDo(t, c, "POST", "/v1/graphql", map[string]any{"query": "{ Get { NamedVectors(nearVector: {vector: [1,2,3], targetVectors: [\"titleVector\"]}, limit: 1) { text _additional { id vectors { titleVector } } } } }"})
	if rows := projectedMap(t, named); len(rows) != 1 || rows[0]["text"] != "named vector" {
		t.Fatal(rows)
	}
	evidence(t, "native130-scopes.json", map[string]any{"tenant_pages": pages, "unqualified": missing, "named_vectors": named})
}

func TestWeaviateNativePartialWritesAndBusinessErrors(t *testing.T) {
	c := nativeClient(t)
	createClass(t, c, "PartialObjects", nil)
	req := Request{Method: "POST", Path: "/v1/batch/objects", Body: rawBody(t, map[string]any{"objects": []any{
		map[string]any{"class": "PartialObjects", "id": "00000000-0000-4000-8000-000000000020", "properties": map[string]any{"text": "native-success"}, "vector": []int{1, 2, 3}},
		map[string]any{"class": "PartialObjects", "id": "00000000-0000-4000-8000-000000000021", "properties": map[string]any{"exact": "invalid-integer"}, "vector": []int{1, 2, 3}},
	}})}
	r, e := c.Do(context.Background(), req)
	if !errors.Is(e, ErrBusiness) || r.Status != 200 || !r.ResponseComplete || !r.WriteOutcomeUnknown || c.Alive() {
		t.Fatal("partial success misrepresented", e, string(r.Body))
	}
	if _, e = c.Do(context.Background(), req); !errors.Is(e, ErrRetired) {
		t.Fatal("write replay permitted", e)
	}
	recovered := nativeClient(t)
	page, e := recovered.Objects(context.Background(), "PartialObjects", "", 0, 100)
	if e != nil || len(projectedMap(t, page)) != 1 {
		t.Fatal(e, string(page.Body))
	}
	bad, e := recovered.Do(context.Background(), Request{Method: "POST", Path: "/v1/graphql", Body: rawBody(t, map[string]any{"query": "{ Get { PartialObjects { absent } } }"})})
	if !errors.Is(e, ErrBusiness) || bad.Status != 200 || !bad.ResponseComplete {
		t.Fatal("GraphQL errors treated as success", e, string(bad.Body))
	}
	evidence(t, "native130-partial.json", map[string]any{"batch": r, "readback": page, "graphql_errors": bad, "explicit_recovery_no_replay": true})
}

func TestWeaviateNativeOriginalLossCancellationCloseAndRecovery(t *testing.T) {
	direct := nativeClient(t)
	createClass(t, direct, "FaultObjects", nil)
	for i, mode := range []string{"loss", "cancel", "close"} {
		t.Run(mode, func(t *testing.T) {
			cfg, secret := nativeConfig(t)
			cfg.Endpoint = os.Getenv("NYADB_WEAVIATE_FAULT_ENDPOINT")
			client, e := Open(context.Background(), cfg, secret)
			if e != nil {
				t.Fatal(e)
			}
			t.Cleanup(client.Close)
			id := fmt.Sprintf("00000000-0000-4000-8000-%012d", 100+i)
			request := Request{Method: "POST", Path: "/v1/objects", Body: rawBody(t, map[string]any{"class": "FaultObjects", "id": id, "properties": map[string]any{"text": "fault130-" + mode}, "vector": []int{1, 2, 3}})}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type result struct {
				r Receipt
				e error
			}
			done := make(chan result, 1)
			go func() { r, e := client.Do(ctx, request); done <- result{r, e} }()
			deadline := time.Now().Add(10 * time.Second)
			for {
				if _, e := os.Stat(filepath.Join(os.Getenv("NYADB_WEAVIATE_EVIDENCE"), "fault130-"+mode+".json")); e == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("original native write not acknowledged")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if mode != "loss" {
				if _, e := client.Do(context.Background(), Request{Method: "GET", Path: "/v1/meta"}); !errors.Is(e, ErrBusy) {
					t.Fatal("active executor overlapped", e)
				}
			}
			if mode == "cancel" {
				cancel()
			}
			if mode == "close" {
				client.Close()
			}
			var got result
			select {
			case got = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("original executor not acknowledged")
			}
			if !errors.Is(got.e, ErrRetired) || !got.r.Submitted || got.r.ResponseComplete || !got.r.WriteOutcomeUnknown || client.Alive() {
				t.Fatal(got.e, got.r)
			}
			if _, e := client.Do(context.Background(), request); !errors.Is(e, ErrRetired) {
				t.Fatal("uncertain replay", e)
			}
			retained := got.r.Clone()
			request.Body[0] = 'X'
			got.r.Request.Body[0] = 'Y'
			if retained.Request.Body[0] != '{' {
				t.Fatal("receipt is mutable")
			}
			recovered := nativeClient(t)
			read := nativeDo(t, recovered, "GET", "/v1/objects/FaultObjects/"+id, nil)
			evidence(t, "native130-"+mode+".json", map[string]any{"uncertain": retained, "readback": read, "original_executor_returned": true, "explicit_recovery_no_replay": true})
		})
	}
}
