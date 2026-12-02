package weaviate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func nativeDataLease(t *testing.T, s *Session, class string) *dataLease {
	t.Helper()
	l, e := s.ReserveDataDocument(s.namespace().Object("collection", class))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	return l.(*dataLease)
}
func nativeDataPage(t *testing.T, l *dataLease, offset int64, limit int) *contract.DataPage {
	t.Helper()
	p, e := l.page(context.Background(), l.object.ProfileID, "Weaviate", l.object.Name, contract.DataOptions{Object: l.object, Offset: offset, Limit: limit})
	if e != nil {
		t.Fatal(e)
	}
	return p
}

func TestWeaviateNativeDataPagingCountBoundsAndOriginalRows(t *testing.T) {
	cfg, _ := nativeConfig(t)
	c := nativeClient(t)
	createClass(t, c, "DataObjects", nil)
	long := strings.Repeat("猫😀", 1100)
	for i, text := range []string{long, "second", "third"} {
		nativeDo(t, c, "POST", "/v1/objects", map[string]any{"class": "DataObjects", "id": fmt.Sprintf("00000000-0000-4000-8000-%012d", 601+i), "properties": map[string]any{"text": text, "exact": int64(9007199254740993)}, "vector": []int{1, 2, 3}})
	}
	s := nativeSession(t, 134, cfg)
	l := nativeDataLease(t, s, "DataObjects")
	p := nativeDataPage(t, l, 0, 1)
	if len(p.Rows) != 1 || !p.HasMore || p.StableOrder || !p.LiveRead || p.Editable == nil || *p.Editable || p.NativeReadJSON == "" || len(p.Columns) != 8 {
		t.Fatal("page semantics", p)
	}
	if p.Rows[0][0].Text != "00000000-0000-4000-8000-000000000601" || !p.Rows[0][2].Truncated || p.Rows[0][3].Text != "[1,2,3]" {
		t.Fatal("original UUID, preview or vector", p.Rows)
	}
	var original struct{ Records Receipt }
	if json.Unmarshal([]byte(p.NativeReadJSON), &original) != nil || !original.Records.ResponseComplete {
		t.Fatal("missing original receipt")
	}
	var pageBody struct {
		Total int `json:"totalResults"`
	}
	if json.Unmarshal(original.Records.Body, &pageBody) != nil || pageBody.Total != 2 {
		t.Fatal("native page length was interpreted as total", pageBody)
	}
	second, last, empty := nativeDataPage(t, l, 1, 1), nativeDataPage(t, l, 2, 1), nativeDataPage(t, l, 3, 1)
	if second.Rows[0][0].Text == p.Rows[0][0].Text || last.HasMore || len(empty.Rows) != 0 || empty.HasMore {
		t.Fatal("live paging", second, last, empty)
	}
	count, e := l.count(context.Background(), 134, "Weaviate", "DataObjects")
	if e != nil || count.Value != 3 || count.NativeJSON == "" {
		t.Fatal("independent aggregate count", count, e)
	}
	row, e := l.row(context.Background(), 134, "Weaviate", "DataObjects", *p.RowRefs[0])
	if e != nil || row.Snapshot.Mode != "values" || !strings.Contains(row.Values["properties"].Text, long) || !strings.Contains(row.Values["properties"].Text, "9007199254740992") {
		t.Fatal("full original values", e)
	}
	chunk, e := l.chunk(context.Background(), 134, "Weaviate", "DataObjects", "properties", *p.RowRefs[0], 1024, 1024)
	if e != nil || len([]rune(chunk.Text)) != 1024 || chunk.NextOffset != 2048 || !chunk.HasMore {
		t.Fatal("bounded unicode continuation", chunk, e)
	}
	if _, e = l.chunk(context.Background(), 134, "Weaviate", "DataObjects", "properties", *p.RowRefs[0], 0, 1025); !errors.Is(e, ErrBounds) {
		t.Fatal("unbounded chunk", e)
	}
	sibling := nativeDataLease(t, s, "DataObjects")
	if _, e = sibling.row(context.Background(), 134, "Weaviate", "DataObjects", *p.RowRefs[0]); !errors.Is(e, ErrInvalid) {
		t.Fatal("cross-document observation", e)
	}
	if _, e = l.page(context.Background(), 134, "Weaviate", "DataObjects", contract.DataOptions{Object: l.object, Limit: 1, SortColumn: "id"}); !errors.Is(e, contract.ErrUnsupported) {
		t.Fatal("unsupported sort", e)
	}
	if _, e = l.page(context.Background(), 135, "Weaviate", "DataObjects", contract.DataOptions{Object: l.object, Limit: 1}); !errors.Is(e, ErrInvalid) {
		t.Fatal("foreign profile", e)
	}
	nativeDo(t, c, "PUT", "/v1/objects/DataObjects/00000000-0000-4000-8000-000000000601", map[string]any{"class": "DataObjects", "id": "00000000-0000-4000-8000-000000000601", "properties": map[string]any{"text": long + "changed suffix"}, "vector": []int{1, 2, 3}})
	if _, e = l.chunk(context.Background(), 134, "Weaviate", "DataObjects", "properties", *p.RowRefs[0], 0, 1024); !errors.Is(e, contract.ErrDataConflict) {
		t.Fatal("stale unseen suffix accepted", e)
	}
	fresh := nativeDataPage(t, l, 0, 1)
	nativeDo(t, c, "DELETE", "/v1/objects/DataObjects/00000000-0000-4000-8000-000000000601", nil)
	if _, e = l.row(context.Background(), 134, "Weaviate", "DataObjects", *fresh.RowRefs[0]); !errors.Is(e, contract.ErrDataConflict) {
		t.Fatal("deleted observation accepted", e)
	}
	nativeDo(t, c, "POST", "/v1/objects", map[string]any{"class": "DataObjects", "id": "00000000-0000-4000-8000-000000000601", "properties": map[string]any{"text": strings.Repeat("猫", (1<<20)/3+1)}, "vector": []int{1, 2, 3}})
	oversized := nativeDataPage(t, l, 0, 1)
	if _, e = l.row(context.Background(), 134, "Weaviate", "DataObjects", *oversized.RowRefs[0]); !errors.Is(e, ErrBounds) {
		t.Fatal("full row bound", e)
	}
	if _, e = l.chunk(context.Background(), 134, "Weaviate", "DataObjects", "properties", *oversized.RowRefs[0], 0, 1024); e != nil {
		t.Fatal("bounded oversized field", e)
	}
	nativeDo(t, c, "POST", "/v1/schema/DataObjects/properties", map[string]any{"name": "added", "dataType": []string{"text"}})
	if _, e = l.page(context.Background(), 134, "Weaviate", "DataObjects", contract.DataOptions{Object: l.object, Limit: 1}); !errors.Is(e, contract.ErrDataConflict) {
		t.Fatal("schema change", e)
	}
	if _, e = l.page(context.Background(), 134, "Weaviate", "DataObjects", contract.DataOptions{Object: l.object, Limit: 1}); !errors.Is(e, ErrRetired) {
		t.Fatal("automatic retry", e)
	}
	evidence(t, "native134-data.json", map[string]any{"page": p, "second": second, "last": last, "empty": empty, "count": count, "full_row": row, "chunk": chunk, "native_page_length": pageBody.Total, "stale_suffix_rejected": true, "schema_change_rejected": true, "deleted_row_rejected": true, "full_row_bound": true})
	l.Close()
	if !reflect.DeepEqual(l.key, [32]byte{}) {
		t.Fatal("retained signing key")
	}
	s.Close()
	if len(s.documents) != 0 {
		t.Fatal("retained documents")
	}
}

func TestWeaviateNativeDataNamedVectorsAndTenantRejection(t *testing.T) {
	cfg, _ := nativeConfig(t)
	c := nativeClient(t)
	createClass(t, c, "DataNamedObjects", map[string]any{"vectorConfig": map[string]any{"title": map[string]any{"vectorizer": map[string]any{"none": map[string]any{}}, "vectorIndexType": "hnsw"}}})
	nativeDo(t, c, "POST", "/v1/objects", map[string]any{"class": "DataNamedObjects", "id": "00000000-0000-4000-8000-000000000611", "properties": map[string]any{"text": "named"}, "vectors": map[string]any{"title": []int{1, 2, 3}}})
	createClass(t, c, "DataTenantObjects", map[string]any{"multiTenancyConfig": map[string]any{"enabled": true}})
	s := nativeSession(t, 1341, cfg)
	l := nativeDataLease(t, s, "DataNamedObjects")
	p := nativeDataPage(t, l, 0, 1)
	if p.Rows[0][4].Text != `{"title":[1,2,3]}` || !p.Rows[0][3].Null {
		t.Fatal("named vectors omitted", p.Rows)
	}
	empty := nativeDataLease(t, s, "DataEmptyObjects")
	createClass(t, c, "DataEmptyObjects", nil)
	if len(nativeDataPage(t, empty, 0, 1).Rows) != 0 {
		t.Fatal("empty class")
	}
	count, e := empty.count(context.Background(), 1341, "Weaviate", "DataEmptyObjects")
	if e != nil || count.Value != 0 {
		t.Fatal("empty count", count, e)
	}
	tenant := nativeDataLease(t, s, "DataTenantObjects")
	if _, e = tenant.page(context.Background(), 1341, "Weaviate", "DataTenantObjects", contract.DataOptions{Object: tenant.object, Limit: 1}); !errors.Is(e, contract.ErrUnsupported) {
		t.Fatal("unqualified tenant data", e)
	}
	if _, e = tenant.count(context.Background(), 1341, "Weaviate", "DataTenantObjects"); !errors.Is(e, contract.ErrUnsupported) {
		t.Fatal("unqualified tenant aggregate", e)
	}
	evidence(t, "native134-named.json", map[string]any{"named": p, "empty_count": count, "unqualified_tenant_rejected": true})
}

func TestWeaviateNativeDataIndependentCancellationAndClose(t *testing.T) {
	cfg, _ := nativeConfig(t)
	c := nativeClient(t)
	for _, name := range []string{"DataCancelObjects", "DataCountObjects"} {
		createClass(t, c, name, nil)
		nativeDo(t, c, "POST", "/v1/objects", map[string]any{"class": name, "id": "00000000-0000-4000-8000-000000000621", "properties": map[string]any{"text": "original field"}, "vector": []int{1, 2, 3}})
	}
	cfg.Endpoint = os.Getenv("NYADB_WEAVIATE_FAULT_ENDPOINT")
	s := nativeSession(t, 1342, cfg)
	l := nativeDataLease(t, s, "DataCancelObjects")
	p := nativeDataPage(t, l, 0, 1)
	wait := func(marker string) {
		t.Helper()
		until := time.Now().Add(15 * time.Second)
		for time.Now().Before(until) {
			if _, e := os.Stat(filepath.Join(os.Getenv("NYADB_WEAVIATE_EVIDENCE"), marker+".json")); e == nil {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("original response not captured", marker)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pageDone := make(chan error, 1)
	go func() {
		_, e := l.page(ctx, 1342, "Weaviate", l.object.Name, contract.DataOptions{Object: l.object, Offset: 1, Limit: 1})
		pageDone <- e
	}()
	wait("fault134-page")
	count, e := l.count(context.Background(), 1342, "Weaviate", l.object.Name)
	if e != nil || count.Value != 1 {
		t.Fatal("held page blocked count", e)
	}
	cancel()
	select {
	case e = <-pageDone:
		if !errors.Is(e, context.Canceled) {
			t.Fatal(e)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("page did not settle")
	}
	if _, e = l.page(context.Background(), 1342, "Weaviate", l.object.Name, contract.DataOptions{Object: l.object, Limit: 1}); !errors.Is(e, ErrRetired) {
		t.Fatal("page replay", e)
	}
	fieldDone := make(chan error, 1)
	go func() {
		_, e := l.chunk(context.Background(), 1342, "Weaviate", l.object.Name, "properties", *p.RowRefs[0], 0, 1024)
		fieldDone <- e
	}()
	wait("fault134-field")
	closed := make(chan struct{})
	go func() { l.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("field close did not settle")
	}
	if e = <-fieldDone; e == nil {
		t.Fatal("closed field published")
	}
	cl := nativeDataLease(t, s, "DataCountObjects")
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	countDone := make(chan error, 1)
	go func() { _, e := cl.count(ctx2, 1342, "Weaviate", cl.object.Name); countDone <- e }()
	wait("fault134-count")
	if len(nativeDataPage(t, cl, 0, 1).Rows) != 1 {
		t.Fatal("held count blocked page")
	}
	cancel2()
	select {
	case e = <-countDone:
		if !errors.Is(e, context.Canceled) {
			t.Fatal(e)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("count did not settle")
	}
	if len(nativeDataPage(t, cl, 0, 1).Rows) != 1 {
		t.Fatal("canceled count retired page")
	}
	reopened := nativeDataLease(t, s, "DataCancelObjects")
	if len(nativeDataPage(t, reopened, 0, 1).Rows) != 1 {
		t.Fatal("explicit reopen failed")
	}
	evidence(t, "native134-cancel.json", map[string]any{"independent_count": count, "original_page_canceled": true, "field_close_settled": true, "count_cancel_kept_page": true, "explicit_reopen": true})
}
