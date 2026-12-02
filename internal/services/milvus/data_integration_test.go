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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestMilvusDataNativeDocuments(t *testing.T) {
	f := deployment(t)
	if os.Getenv("NYADB_MILVUS_DATA_IT") != "1" {
		t.Skip("data fixture required")
	}
	target := f.Targets[0]
	cfg := f.config(target.Mode, target.Endpoint)
	ctx := context.Background()
	admin := deploymentReady(t, cfg, f.Password)
	nativeCall(t, admin, "databases/create", map[string]any{"dbName": "data166"})
	createCollection(t, admin, "data166", "rows166")
	createCollection(t, admin, "default", "rows166")
	long := strings.Repeat("猫", 3000) + "end"
	nativeCall(t, admin, "entities/insert", map[string]any{"dbName": "data166", "collectionName": "rows166", "data": []any{
		map[string]any{"id": json.Number("9007199254740993"), "vector": []int{1, 0}, "title": long, "optional": nil, "nested": map[string]any{"label": "猫"}},
		map[string]any{"id": 2, "vector": []int{0, 1}, "title": "two", "extra": true},
		map[string]any{"id": 3, "vector": []int{1, 1}, "title": "three"}}})
	session := scopedSession(t, 166, cfg, f.Password)
	object := session.Namespace("data166").Object("table", "rows166")
	reserve := func() *dataLease {
		t.Helper()
		l, e := session.ReserveDataDocument(object)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { l.Close() })
		return l.(*dataLease)
	}
	lease := reserve()
	runtime := lease.Runtime()
	options := contract.DataOptions{Object: object, Limit: 1}
	var original contract.RowRef
	var pages []*contract.DataPage
	t.Run("qualified-pages-exact-values", func(t *testing.T) {
		seen := map[string]bool{}
		for i := int64(0); i < 3; i++ {
			options.Offset = i
			p, e := runtime.AdvancedLoader(ctx, 166, "data166", "rows166", options)
			if e != nil || p == nil || len(p.Rows) != 1 {
				t.Fatal("native page", e)
			}
			pages = append(pages, p)
			if p.HasMore != (i < 2) || !p.LiveRead || p.StableOrder || p.NativeReadJSON == "" {
				t.Fatal("native page semantics")
			}
			key := slices.Index(p.Columns, "id")
			cell := p.Rows[0][key].Value
			if cell.Kind != contract.Integer || seen[cell.Text] {
				t.Fatal("native primary key")
			}
			seen[cell.Text] = true
			if cell.Text == "9007199254740993" {
				original = *p.RowRefs[0]
				title := p.Rows[0][slices.Index(p.Columns, "title")]
				if !title.Truncated || len([]rune(title.Text)) != 1024 {
					t.Fatal("preview bounds")
				}
			}
		}
		if len(seen) != 3 || original.Table == "" {
			t.Fatal("missing rows")
		}
	})
	if original.Table == "" {
		t.Fatal("missing original read")
	}
	t.Run("complete-row-and-field", func(t *testing.T) {
		r, e := runtime.RowReader(ctx, 166, "data166", "rows166", original)
		if e != nil || r.Values["title"].Text != long || r.Values["id"].Text != "9007199254740993" || r.Snapshot.Mode != "values" || r.PreviewSnapshot.Mode != "fingerprints" {
			t.Fatal("complete row", e)
		}
		chunk, e := runtime.Chunk(ctx, 166, "data166", "rows166", "title", original, 1024, 1024)
		if e != nil || len([]rune(chunk.Text)) != 1024 || !chunk.HasMore {
			t.Fatal("field continuation", e)
		}
		if _, e = runtime.Chunk(ctx, 166, "data166", "rows166", "title", original, 0, 1025); !errors.Is(e, ErrBounds) {
			t.Fatal("chunk bounds", e)
		}
		deploymentEvidence(t, f, "data166-complete-row", r)
	})
	t.Run("native-count-and-identity", func(t *testing.T) {
		c, e := runtime.CountObservation(ctx, 166, "data166", "rows166")
		if e != nil || c.Value != 3 || c.NativeJSON == "" {
			t.Fatal("native count", e)
		}
		m, e := runtime.TableMetadata(ctx, 166, "data166", "rows166")
		if e != nil || m.Incarnation == "" || m.Object != object {
			t.Fatal("native incarnation", e)
		}
		deploymentEvidence(t, f, "data166-count", c)
		deploymentEvidence(t, f, "data166-metadata", m)
	})
	t.Run("reject-foreign-and-unsupported", func(t *testing.T) {
		options.Offset = 0
		if _, e := runtime.AdvancedLoader(ctx, 167, "data166", "rows166", options); e == nil {
			t.Fatal("foreign profile")
		}
		if _, e := runtime.AdvancedLoader(ctx, 166, "default", "rows166", options); e == nil {
			t.Fatal("foreign namespace")
		}
		invalid := options
		invalid.Sorts = []contract.DataSortRule{{Column: "id"}}
		if _, e := runtime.AdvancedLoader(ctx, 166, "data166", "rows166", invalid); !errors.Is(e, contract.ErrUnsupported) {
			t.Fatal("sort accepted", e)
		}
		invalid = options
		invalid.Offset = 16384
		if _, e := runtime.AdvancedLoader(ctx, 166, "data166", "rows166", invalid); !errors.Is(e, ErrBounds) {
			t.Fatal("native window bound", e)
		}
		foreign := reserve()
		if _, e := foreign.Runtime().RowReader(ctx, 166, "data166", "rows166", original); e == nil {
			t.Fatal("foreign original token")
		}
		forged := original
		forged.Values = [][]byte{bytes.Clone(original.Values[0])}
		forged.Values[0][len(forged.Values[0])/2] ^= 1
		if _, e := runtime.RowReader(ctx, 166, "data166", "rows166", forged); e == nil {
			t.Fatal("forged original token")
		}
	})
	t.Run("added-dynamic-field-conflicts", func(t *testing.T) {
		nativeCall(t, admin, "entities/upsert", map[string]any{"dbName": "data166", "collectionName": "rows166", "data": []any{map[string]any{"id": json.Number("9007199254740993"), "vector": []int{1, 0}, "title": long, "nested": map[string]any{"label": "猫"}, "new_field": "new"}}})
		if _, e := runtime.RowReader(ctx, 166, "data166", "rows166", original); !errors.Is(e, contract.ErrDataConflict) {
			t.Fatal("original complete record changed", e)
		}
	})
	t.Run("same-name-recreation-retires-original", func(t *testing.T) {
		nativeCall(t, admin, "collections/drop", map[string]any{"dbName": "data166", "collectionName": "rows166"})
		createCollection(t, admin, "data166", "rows166")
		options.Offset = 0
		if _, e := runtime.AdvancedLoader(ctx, 166, "data166", "rows166", options); !errors.Is(e, contract.ErrDataConflict) {
			t.Fatal("recreated collection accepted", e)
		}
		if _, e := runtime.AdvancedLoader(ctx, 166, "data166", "rows166", options); !errors.Is(e, ErrRetired) {
			t.Fatal("failed page replay", e)
		}
		fresh := reserve()
		p, e := fresh.Runtime().AdvancedLoader(ctx, 166, "data166", "rows166", options)
		if e != nil || len(p.Rows) != 0 || len(p.Columns) != 2 {
			t.Fatal("empty native collection", e)
		}
		nativeCall(t, admin, "entities/insert", map[string]any{"dbName": "data166", "collectionName": "rows166", "data": []any{map[string]any{"id": json.Number("9007199254740993"), "vector": []int{1, 0}, "title": "final166"}}})
	})
	t.Run("varchar-native-key", func(t *testing.T) {
		nativeCall(t, admin, "collections/create", map[string]any{"dbName": "data166", "collectionName": "strings166", "dimension": 2, "metricType": "COSINE", "idType": "VarChar", "autoID": false, "params": map[string]any{"max_length": 256, "consistencyLevel": "Strong"}})
		key := "quote\"猫\\next"
		nativeCall(t, admin, "entities/insert", map[string]any{"dbName": "data166", "collectionName": "strings166", "data": []any{map[string]any{"id": key, "vector": []int{1, 0}, "title": "native string primary"}}})
		obj := session.Namespace("data166").Object("table", "strings166")
		l, e := session.ReserveDataDocument(obj)
		if e != nil {
			t.Fatal(e)
		}
		defer l.Close()
		runtime := l.Runtime()
		p, e := runtime.AdvancedLoader(ctx, 166, "data166", "strings166", contract.DataOptions{Object: obj, Limit: 10})
		if e != nil || len(p.Rows) != 1 {
			t.Fatal("native varchar page", e)
		}
		r, e := runtime.RowReader(ctx, 166, "data166", "strings166", *p.RowRefs[0])
		if e != nil || r.Values["id"].Kind != contract.Text || r.Values["id"].Text != key {
			t.Fatal("native varchar original", e)
		}
		deploymentEvidence(t, f, "data166-varchar", r)
	})
	t.Run("cancel-and-close", func(t *testing.T) {
		fresh := reserve()
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if _, e := fresh.Runtime().AdvancedLoader(cancelled, 166, "data166", "rows166", options); !errors.Is(e, context.Canceled) {
			t.Fatal("cancel", e)
		}
		if e := fresh.Close(); e != nil {
			t.Fatal(e)
		}
		if e := fresh.Close(); e != nil {
			t.Fatal(e)
		}
		if _, e := fresh.Runtime().CountObservation(ctx, 166, "data166", "rows166"); !errors.Is(e, contract.ErrRevoked) {
			t.Fatal("closed lease", e)
		}
		session.Close()
		if _, e := session.ReserveDataDocument(object); !errors.Is(e, contract.ErrRevoked) {
			t.Fatal("closed session", e)
		}
	})
	deploymentEvidence(t, f, "data166-pages", pages)
}

func TestMilvusDataIndependentReadback(t *testing.T) {
	f := deployment(t)
	if os.Getenv("NYADB_MILVUS_DATA_IT") != "1" {
		t.Skip("data fixture required")
	}
	roots := x509.NewCertPool()
	raw, e := os.ReadFile(f.CA)
	if e != nil || !roots.AppendCertsFromPEM(raw) {
		t.Fatal("readback CA", e)
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "milvus.fixture", MinVersion: tls.VersionTLS12}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 10 * time.Second}
	cases := []struct {
		database, collection, label string
		id                          any
		title                       string
	}{
		{"data166", "rows166", "data166", json.Number("9007199254740993"), "final166"},
		{"data166", "strings166", "data166-varchar", "quote\"猫\\next", "native string primary"},
		{"ui166", "grid166", "data166-ui", json.Number("9007199254740993"), strings.Repeat("猫😀", 1200)},
		{"fault166", "rows166", "data166-fault", json.Number("166"), "original native row"},
	}
	for _, item := range cases {
		input, e := json.Marshal(map[string]any{"dbName": item.database, "collectionName": item.collection, "filter": "", "limit": 10, "outputFields": []string{"*"}, "consistencyLevel": "Strong"})
		if e != nil {
			t.Fatal(e)
		}
		req, e := http.NewRequestWithContext(t.Context(), "POST", f.Targets[0].Endpoint+"/v2/vectordb/entities/query", bytes.NewReader(input))
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer root:"+f.Password)
		response, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		raw, e = io.ReadAll(io.LimitReader(response.Body, 1<<20))
		response.Body.Close()
		if e != nil || response.StatusCode != 200 {
			t.Fatal("independent response", e)
		}
		var value struct {
			Code json.Number
			Data []map[string]any
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if decoder.Decode(&value) != nil || value.Code != "0" && value.Code != "200" || len(value.Data) != 1 || value.Data[0]["id"] != item.id || value.Data[0]["title"] != item.title {
			t.Fatal("independent final native values", item.label)
		}
		deploymentEvidence(t, f, item.label+"-independent-readback", map[string]any{"raw": json.RawMessage(raw), "status": response.StatusCode, "verified_chains": len(response.TLS.VerifiedChains)})
	}
}
