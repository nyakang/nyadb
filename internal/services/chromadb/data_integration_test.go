package chromadb

import (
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

	"github.com/nyakang/nyadb/internal/db/contract"
)

func nativeDataLease(t *testing.T, s *Session, o contract.ObjectRef) *dataLease {
	t.Helper()
	l, e := s.ReserveDataDocument(o)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	return l.(*dataLease)
}
func nativeDataPage(t *testing.T, l *dataLease, offset int64, limit int, selector string) *contract.DataPage {
	t.Helper()
	o := contract.DataOptions{Object: l.object, Offset: offset, Limit: limit}
	if selector != "" {
		o.FilterColumn, o.FilterMode, o.FilterValue = "metadata", "chromadb_where", selector
	}
	p, e := l.page(context.Background(), l.object.ProfileID, l.object.Schema, l.object.Name, o)
	if e != nil {
		t.Fatal("native data page", e)
	}
	return p
}
func TestChromaNativeDataUUIDPagingExactFieldsAndReplacement(t *testing.T) {
	cfg, secret, dir := nativeConfig(t, false)
	c := nativeOpen(t, cfg, secret)
	collection := nativeCollection(t, c, "native126-data")
	path := c.collectionsPath() + "/" + collection.ID
	memo := strings.Repeat("猫😀", 1100)
	body, _ := json.Marshal(map[string]any{"ids": []string{"one", "two", "empty"}, "embeddings": [][]int{{1, 0}, {0, 1}, {1, 1}}, "documents": []any{memo, "second 中文", nil}, "metadatas": []any{map[string]any{"big": json.Number("9007199254740993"), "tag": "selected", "id": "metadata-id", "document": "collision"}, map[string]any{"tag": "selected"}, nil}, "uris": []any{"file:///original/image.png", nil, nil}})
	nativeDo(t, c, "POST", path+"/add", string(body))
	s := nativeSession(t, cfg, secret)
	object := s.namespace().Object("collection", collection.ID)
	l := nativeDataLease(t, s, object)
	runtime := l.Runtime()
	if !runtime.Capabilities.Documents || runtime.Capabilities.EditableTables || !runtime.Capabilities.Export || !runtime.Capabilities.JSONL || runtime.Exporter == nil || runtime.JSONL == nil || runtime.Saver != nil || runtime.Importer != nil || slices.Contains(runtime.ExportFormats, "sql") {
		t.Fatal("unsupported data capabilities")
	}
	first := nativeDataPage(t, l, 0, 1, "")
	second := nativeDataPage(t, l, 1, 1, "")
	third := nativeDataPage(t, l, 2, 1, "")
	if !first.HasMore || third.HasMore || first.StableOrder || !first.LiveRead || first.KeysetAvailable || first.NativeReadJSON == "" || len(first.ColumnMetadata) != 5 || first.Editable == nil || *first.Editable {
		t.Fatal("paging scope or receipt lost")
	}
	pages := []*contract.DataPage{first, second, third}
	seen := map[string]*contract.DataPage{}
	for _, p := range pages {
		if len(p.Rows) != 1 || len(p.Rows[0]) != 5 || seen[p.Rows[0][0].Text] != nil {
			t.Fatal("offset paging lost record")
		}
		seen[p.Rows[0][0].Text] = p
	}
	one := seen["one"]
	if one == nil || !one.Rows[0][1].Truncated || len([]rune(one.Rows[0][1].Text)) != 1024 || !strings.Contains(one.Rows[0][2].Text, "9007199254740993") || one.Rows[0][3].Value.Kind != contract.JSON || one.Rows[0][4].Text != "file:///original/image.png" || !seen["empty"].Rows[0][1].Null || !seen["empty"].Rows[0][2].Null {
		t.Fatal("typed/null/URI/exact metadata projection lost")
	}
	ref := *one.RowRefs[0]
	row, e := l.row(context.Background(), object.ProfileID, object.Schema, object.Name, ref)
	if e != nil || row.Values["document"].Text != memo || row.Values["id"].Text != "one" || row.Snapshot.Mode != "values" || len(row.Snapshot.Original) != 5 {
		t.Fatal("complete original row lost", e)
	}
	if !reflect.DeepEqual(row.PreviewSnapshot, one.RowSnapshots[0]) || row.Snapshot.Metadata == "" || row.Snapshot.Metadata != row.PreviewSnapshot.Metadata || !reflect.DeepEqual(row.Snapshot.Fingerprints, row.PreviewSnapshot.Fingerprints) || !reflect.DeepEqual(row.Snapshot.Ref, row.PreviewSnapshot.Ref) {
		t.Fatal("complete original row lost preview validation")
	}
	empty, e := l.row(context.Background(), object.ProfileID, object.Schema, object.Name, *seen["empty"].RowRefs[0])
	if e != nil || !reflect.DeepEqual(empty.PreviewSnapshot, seen["empty"].RowSnapshots[0]) || empty.Snapshot.Fingerprints[1] != nil || empty.Snapshot.Fingerprints[2] != nil || empty.Snapshot.Original[1].Kind != contract.Null || !empty.Values["document"].Null {
		t.Fatal("complete original null validation lost", e)
	}
	chunk, e := l.chunk(context.Background(), object.ProfileID, object.Schema, object.Name, "document", ref, 1024, 1024)
	if e != nil || chunk.NextOffset != 2048 || !chunk.HasMore || chunk.TotalUnits != 2200 || chunk.Text != string([]rune(memo)[1024:2048]) {
		t.Fatal("bounded Unicode chunk lost", e)
	}
	if _, e = l.chunk(context.Background(), object.ProfileID, object.Schema, object.Name, "document", ref, 0, 1025); !errors.Is(e, ErrBounds) {
		t.Fatal("unbounded field accepted", e)
	}
	foreign := ref
	foreign.Object.ProfileID++
	if _, e = l.row(context.Background(), object.ProfileID, object.Schema, object.Name, foreign); !errors.Is(e, ErrInvalid) {
		t.Fatal("foreign identity accepted", e)
	}
	forged := ref
	forged.TypedValues = []contract.Cell{{Kind: contract.Text, Text: "two"}}
	if _, e = l.row(context.Background(), object.ProfileID, object.Schema, object.Name, forged); !errors.Is(e, ErrInvalid) {
		t.Fatal("forged typed ID accepted", e)
	}
	sibling := nativeDataLease(t, s, object)
	if _, e = sibling.row(context.Background(), object.ProfileID, object.Schema, object.Name, ref); !errors.Is(e, ErrInvalid) {
		t.Fatal("another document accepted signature", e)
	}
	filtered := nativeDataPage(t, l, 0, 10, `{"where":{"big":{"$eq":9007199254740993}},"where_document":{"$contains":"猫😀猫"}}`)
	if len(filtered.Rows) != 1 || filtered.Rows[0][0].Text != "one" {
		t.Fatal("native where/where_document lost")
	}
	count, e := l.count(context.Background(), object.ProfileID, object.Schema, object.Name)
	if e != nil || count.Value != 3 || count.NativeJSON == "" || count.Warning == "" {
		t.Fatal("whole collection count lost", e)
	}
	for _, selector := range []string{`{"where":{},"where":{}}`, `{"where":{"x":1,"x":2}}`, `{"offset":1}`, `{"where":[]}`, `null`} {
		if validateDataSelector(selector) == nil {
			t.Fatal("unsupported selector accepted", selector)
		}
	}
	if _, e = l.page(context.Background(), object.ProfileID, object.Schema, object.Name, contract.DataOptions{Object: object, Limit: 1, SortColumn: "id"}); !errors.Is(e, contract.ErrUnsupported) {
		t.Fatal("unsupported order accepted", e)
	}
	nativeDo(t, c, "POST", path+"/update", `{"ids":["one"],"documents":["changed"]}`)
	if _, e = l.chunk(context.Background(), object.ProfileID, object.Schema, object.Name, "document", ref, 1024, 100); !errors.Is(e, contract.ErrDataConflict) {
		t.Fatal("changed record supplied stale suffix", e)
	}
	huge, _ := json.Marshal(map[string]any{"ids": []string{"large"}, "embeddings": [][]int{{1, 0}}, "documents": []string{strings.Repeat("x", (1<<20)+1)}})
	nativeDo(t, c, "POST", path+"/add", string(huge))
	large := nativeDataPage(t, l, 0, 10, `{"where_document":{"$contains":"xxx"}}`)
	if len(large.Rows) != 1 || !large.Rows[0][1].Truncated {
		t.Fatal("large preview failed")
	}
	if _, e = l.row(context.Background(), object.ProfileID, object.Schema, object.Name, *large.RowRefs[0]); !errors.Is(e, ErrBounds) {
		t.Fatal("unbounded complete row accepted", e)
	}
	nativeDo(t, c, "PUT", path, `{"new_name":"native126-renamed"}`)
	metadata, e := l.metadata(context.Background(), object.ProfileID, object.Schema, object.Name)
	if e != nil || metadata.Object != object || metadata.Incarnation != collection.ID || metadata.Name != object.Name || !strings.Contains(metadata.Definition, "native126-renamed") {
		t.Fatal("rename changed UUID", e)
	}
	nativeDo(t, c, "DELETE", c.collectionsPath()+"/native126-renamed", "")
	replacement := nativeCollection(t, c, "native126-renamed")
	if _, e = l.page(context.Background(), object.ProfileID, object.Schema, object.Name, contract.DataOptions{Object: object, Limit: 1}); !errors.Is(e, ErrIdentity) {
		t.Fatal("same name replacement substituted", e)
	}
	if _, e = l.page(context.Background(), object.ProfileID, object.Schema, object.Name, contract.DataOptions{Object: object, Limit: 1}); !errors.Is(e, ErrRetired) {
		t.Fatal("failed original page replayed", e)
	}
	nativeEvidence(t, dir, "native126-data.json", map[string]any{"object": object, "pages": pages, "filtered": filtered, "count": count, "complete_row": row, "chunk": chunk, "renamed_metadata": metadata, "replacement": replacement, "changed_suffix_rejected": true, "full_row_bound_enforced": true})
	l.Close()
	if !reflect.DeepEqual(l.key, [32]byte{}) || len(s.documents) != 1 {
		t.Fatal("closed document retained signing key")
	}
	s.Close()
	if len(s.documents) != 0 {
		t.Fatal("session retained document leases")
	}
}

func TestChromaNativeDataOriginalCancellationAndIndependentReads(t *testing.T) {
	cfg, secret, dir := nativeConfig(t, false)
	c := nativeOpen(t, cfg, secret)
	collection := nativeCollection(t, c, "native126-cancel")
	path := c.collectionsPath() + "/" + collection.ID
	nativeDo(t, c, "POST", path+"/add", `{"ids":["fault126-field"],"embeddings":[[1,0]],"documents":["field original"],"metadatas":[{"tag":"fault126-cancel"}]}`)
	proxy, _, _ := nativeConfig(t, true)
	s := nativeSession(t, proxy, secret)
	object := s.namespace().Object("collection", collection.ID)
	l := nativeDataLease(t, s, object)
	p := nativeDataPage(t, l, 0, 1, "")
	waitMarker := func(name string) {
		t.Helper()
		end := time.Now().Add(20 * time.Second)
		for time.Now().Before(end) {
			if _, e := os.Stat(filepath.Join(dir, name+".json")); e == nil {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("original real request not observed", name)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, e := l.page(ctx, object.ProfileID, object.Schema, object.Name, contract.DataOptions{Object: object, Limit: 1, FilterColumn: "metadata", FilterMode: "chromadb_where", FilterValue: `{"where":{"tag":"fault126-cancel"}}`})
		done <- e
	}()
	waitMarker("fault126-cancel")
	count, e := l.count(context.Background(), object.ProfileID, object.Schema, object.Name)
	if e != nil || count.Value != 1 {
		t.Fatal("held page blocked independent count", e)
	}
	cancel()
	select {
	case e = <-done:
		if !errors.Is(e, context.Canceled) {
			t.Fatal("page cancellation did not settle original", e)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("page cancel stalled")
	}
	if _, e = l.page(context.Background(), object.ProfileID, object.Schema, object.Name, contract.DataOptions{Object: object, Limit: 1}); !errors.Is(e, ErrRetired) {
		t.Fatal("canceled page replayed", e)
	}
	fieldDone := make(chan error, 1)
	go func() {
		_, e := l.chunk(context.Background(), object.ProfileID, object.Schema, object.Name, "document", *p.RowRefs[0], 0, 1024)
		fieldDone <- e
	}()
	waitMarker("fault126-field")
	closed := make(chan struct{})
	go func() { l.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("close failed to await field executor")
	}
	if e = <-fieldDone; e == nil {
		t.Fatal("closed field produced data")
	}
	if len(s.documents) != 0 {
		t.Fatal("closed original retained lease")
	}
	fresh := nativeDataLease(t, s, object)
	if got := nativeDataPage(t, fresh, 0, 1, ""); len(got.Rows) != 1 {
		t.Fatal("explicit new document failed")
	}
	nativeEvidence(t, dir, "native126-cancellation.json", map[string]any{"object": object, "count_while_page_held": count, "original_page_cancelled": true, "original_field_close_acknowledged": true, "no_page_replay": true, "explicit_reopen_read": true})
}
