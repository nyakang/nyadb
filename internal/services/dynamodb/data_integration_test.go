package dynamodb

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func dataFixture(t *testing.T) nativeFixture {
	t.Helper()
	if os.Getenv("NYADB_DYNAMODB_DATA_IT") != "1" {
		t.Skip("owned data fixture required")
	}
	f := sessionFixture(t)
	f.Table = "data181"
	return f
}
func data181(t *testing.T, s *Session, table string) *dataLease {
	t.Helper()
	l, e := s.ReserveDataDocument(s.Namespace("").Object("table", table))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	return l.(*dataLease)
}
func options181(l *dataLease, filter string, limit int) contract.DataOptions {
	return contract.DataOptions{Object: l.object, Limit: limit, FilterColumn: "_dynamodb_request", FilterMode: "dynamodb_native", FilterValue: filter}
}
func page181(t *testing.T, l *dataLease, o contract.DataOptions) *contract.DataPage {
	t.Helper()
	p, e := l.Runtime().AdvancedLoader(t.Context(), l.object.ProfileID, l.object.Catalog, l.object.Name, o)
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func row181(t *testing.T, l *dataLease, p *contract.DataPage, i int) *contract.DataRow {
	t.Helper()
	r, e := l.Runtime().RowReader(t.Context(), l.object.ProfileID, l.object.Catalog, l.object.Name, *p.RowRefs[i])
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func TestDynamoDBNativeDataPagingCountsAndTypedRows(t *testing.T) {
	f := dataFixture(t)
	ctx := t.Context()
	var calls atomic.Int32
	proxy := httptest.NewServer(forward179(t, f, func(_ http.ResponseWriter, _ *http.Request, _ []byte, _ int, _ []byte) bool {
		calls.Add(1)
		return false
	}))
	defer proxy.Close()
	cfg := config(f)
	cfg.Endpoint = proxy.URL
	s := session179(t, 181, cfg, f.Secret, f.Token)
	before := calls.Load()
	l := data181(t, s, f.Table)
	other := data181(t, s, f.Table)
	if calls.Load() != before || l.Runtime().Saver != nil || l.Runtime().PreviewEdits == nil || l.Runtime().SubmitEdits == nil || !l.Runtime().Capabilities.EditableTables {
		t.Fatal("reservation performed IO or failed to bind native write executors")
	}
	for _, o := range []contract.ObjectRef{s.Namespace("").Object("view", f.Table), {ProfileID: 182, Catalog: "us-east-1", Kind: "table", Name: f.Table}, {ProfileID: 181, Catalog: "other", Kind: "table", Name: f.Table}} {
		if _, e := s.ReserveDataDocument(o); e == nil {
			t.Fatal("foreign object reserved")
		}
	}
	var reserved []contract.DataDocumentLease
	for n := 0; n < 30; n++ {
		v, e := s.ReserveDataDocument(l.object)
		if e != nil {
			t.Fatal(e)
		}
		reserved = append(reserved, v)
	}
	if _, e := s.ReserveDataDocument(l.object); !errors.Is(e, ErrBounds) {
		t.Fatal("unbounded data document leases", e)
	}
	for _, v := range reserved {
		v.Close()
	}
	if calls.Load() != before {
		t.Fatal("reservation capacity performed native IO")
	}
	metadata, e := l.metadata(ctx, 181, "us-east-1", f.Table)
	if e != nil || metadata.Object != l.object || metadata.Engine != "DynamoDB" || len(metadata.Indexes) != 4 {
		t.Fatal("original data metadata", e)
	}
	info, e := l.info(ctx, 181, "us-east-1", f.Table)
	if e != nil || info.AutoIncrement != nil || info.Collation != "" || info.EstimatedRows == nil {
		t.Fatal("native table information", e)
	}
	o := options181(l, `{"filter":{"pk":"page181"},"sort":{"sk":1}}`, 2)
	first := page181(t, l, o)
	if len(first.Rows) != 2 || first.NextCursor == nil || first.CurrentCursor == nil || !first.LiveRead || first.StableOrder || first.PagingMode != "cursor" {
		t.Fatal("first native page")
	}
	next := o
	next.After = first.NextCursor
	next.Offset = 2
	second := page181(t, l, next)
	repeat := page181(t, l, next)
	back := o
	back.After = first.CurrentCursor
	again := page181(t, l, back)
	if !reflect.DeepEqual(second.Rows, repeat.Rows) || !reflect.DeepEqual(first.Rows, again.Rows) {
		t.Fatal("original boundaries changed")
	}
	wrong := *first.NextCursor
	wrong.Table = "foreign"
	wrongOptions := next
	wrongOptions.After = &wrong
	before = calls.Load()
	for _, bad := range []contract.DataOptions{wrongOptions, {Object: l.object, Limit: 2, Offset: 4}, func() contract.DataOptions { v := next; v.Limit = 3; return v }(), func() contract.DataOptions { v := next; v.FilterValue = `{"filter":{"pk":"elsewhere"}}`; return v }()} {
		if _, e := l.page(ctx, 181, "us-east-1", f.Table, bad); e == nil {
			t.Fatal("invalid boundary accepted")
		}
	}
	if _, e := other.page(ctx, 181, "us-east-1", f.Table, next); e == nil {
		t.Fatal("foreign lease accepted cursor")
	}
	if calls.Load() != before {
		t.Fatal("invalid cursor performed IO")
	}
	reset := page181(t, l, o)
	before = calls.Load()
	if _, e := l.page(ctx, 181, "us-east-1", f.Table, next); e == nil || calls.Load() != before {
		t.Fatal("old range survived reset")
	}
	full := row181(t, l, reset, 0)
	var doc map[string]any
	if decodeNativeJSON([]byte(full.Values["document"].Text), &doc, DocumentLimit) != nil || doc["_id"] != "user real id" {
		t.Fatal("full user document lost")
	}
	taggedAmount := doc["amount"].(map[string]any)[typeTag].(map[string]any)
	if taggedAmount["value"] != "12345678901234567890.123456789012345678" {
		t.Fatal("decimal rounded")
	}
	if !reset.Rows[0][1].Truncated || len([]rune(reset.Rows[0][1].Text)) != 1024 || full.Snapshot.Mode != "values" || full.PreviewSnapshot.Mode != "fingerprints" {
		t.Fatal("bounded preview or complete snapshot")
	}
	chunks := ""
	for offset := int64(0); ; {
		chunk, e := l.chunk(ctx, 181, "us-east-1", f.Table, "document", *reset.RowRefs[0], offset, 1024)
		if e != nil || len([]rune(chunk.Text)) > 1024 {
			t.Fatal("bounded chunk", e)
		}
		chunks += chunk.Text
		offset = chunk.NextOffset
		if !chunk.HasMore {
			break
		}
	}
	if chunks != full.Values["document"].Text {
		t.Fatal("field chunks changed complete typed document")
	}
	ref := *reset.RowRefs[0]
	ref.Values = [][]byte{append([]byte(nil), ref.Values[0]...)}
	ref.Values[0][len(ref.Values[0])-3] ^= 1
	before = calls.Load()
	if _, e := l.row(ctx, 181, "us-east-1", f.Table, ref); e == nil || calls.Load() != before {
		t.Fatal("forged original row reached service")
	}
	sparse := page181(t, other, options181(other, `{"filter":{"pk":"page181","sk":{"$gte":1},"keep":true}}`, 2))
	if len(sparse.Rows) != 1 || !strings.Contains(sparse.Rows[0][0].Text, `"sk":4`) {
		t.Fatal("empty filtered pages lost matching record")
	}
	index := data181(t, s, f.Table)
	projected := page181(t, index, options181(index, `{"filter":{"$index":"only_keys","gpk":"page181"}}`, 2))
	if projected.ReadWarning == "" || strings.Contains(projected.Rows[0][1].Text, "payload") {
		t.Fatal("projected item incorrectly complete")
	}
	if _, e := index.Runtime().PreviewEdits(ctx, 181, "us-east-1", f.Table, []contract.DataEdit{{
		Kind: "update", Original: projected.RowSnapshots[0], Values: map[string]contract.DataValue{
			"document": {Kind: contract.JSON, Text: projected.Rows[0][1].Text},
		},
	}}); !errors.Is(e, contract.ErrUnsupported) {
		t.Fatal("partial projection unexpectedly accepted a write", e)
	}
	projectedFull := row181(t, index, projected, 0)
	if !strings.Contains(projectedFull.Values["document"].Text, "payload") {
		t.Fatal("explicit full base item missing")
	}
	if !reflect.DeepEqual(projectedFull.PreviewSnapshot, projected.RowSnapshots[0]) || reflect.DeepEqual(projectedFull.Snapshot.Ref, projectedFull.PreviewSnapshot.Ref) {
		t.Fatal("projection completion replaced original preview or promoted grants silently")
	}
	if !reflect.DeepEqual(full.PreviewSnapshot, reset.RowSnapshots[0]) || !reflect.DeepEqual(full.Snapshot.Ref, full.PreviewSnapshot.Ref) {
		t.Fatal("complete base item changed original identity")
	}
	c, e := Open(ctx, config(f), f.Secret, f.Token)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	table, _, e := c.Table(ctx, f.Table)
	if e != nil {
		t.Fatal(e)
	}
	filtered, e := c.CountItems(ctx, table, []byte(`{"pk":"page181","keep":true}`))
	if e != nil || filtered.Value != 1 {
		t.Fatal("native filtered COUNT", e)
	}
	count, e := l.count(ctx, 181, "us-east-1", f.Table)
	if e != nil || count.Value != 1007 || count.Label != "全表条目数" {
		t.Fatal("whole table native COUNT", count, e)
	}
	independent := fixtureAdmin(t, f, "Scan", map[string]any{"TableName": f.Table, "Select": "COUNT"})
	var actual struct{ Count int64 }
	_ = json.Unmarshal(independent, &actual)
	if actual.Count != count.Value {
		t.Fatal("independent count differs")
	}
	// A later mutation cannot be mislabeled as the original row observation.
	nativeDo(t, c, "UpdateItem", map[string]any{"TableName": f.Table, "Key": key177("page181", "1"), "UpdateExpression": "SET payload=:v", "ExpressionAttributeValues": map[string]any{":v": map[string]string{"S": "changed"}}})
	_, e = l.row(ctx, 181, "us-east-1", f.Table, *reset.RowRefs[0])
	if !errors.Is(e, contract.ErrDataConflict) {
		t.Fatal("changed row accepted", e)
	}
	var failure *contract.DataReadError
	if !errors.As(e, &failure) || failure.NativeJSON == "" {
		t.Fatal("original failed read evidence missing")
	}
	// Live traversal sees new items independently; no snapshot claim.
	nativeDo(t, c, "PutItem", map[string]any{"TableName": f.Table, "Item": map[string]any{"pk": map[string]string{"S": "page181"}, "sk": map[string]string{"N": "5"}, "payload": map[string]string{"S": "live insertion"}}})
	live := page181(t, l, options181(l, `{"filter":{"pk":"page181"}}`, 10))
	if len(live.Rows) != 5 || !live.LiveRead {
		t.Fatal("live traversal claim")
	}
	saveEvidence(t, f, "native-data181-reading", map[string]any{"first": first, "second": second, "full": full, "projected": projected, "projected_full": projectedFull, "sparse": sparse, "filtered_count": filtered, "whole_count": count, "independent_count": json.RawMessage(independent), "failure": failure, "live": live, "invalid_cursor_no_io": true, "reset_revokes_previous_range": true, "complete_chunk_matches": true, "reservation_no_io": true, "no_snapshot_claim": true, "public_provider": false})
}

func TestDynamoDBNativeDataBinaryIdentityAndRecreation(t *testing.T) {
	f := dataFixture(t)
	ctx := t.Context()
	s := session179(t, 181, config(f), f.Secret, f.Token)
	l := data181(t, s, "data181binary")
	p := page181(t, l, contract.DataOptions{Object: l.object, Limit: 2})
	full := row181(t, l, p, 0)
	if !strings.Contains(full.Values["key"].Text, `"type":"binary"`) || !strings.Contains(full.Values["document"].Text, `"_id":"actual id"`) {
		t.Fatal("binary key/user identity")
	}
	fixtureAdmin(t, f, "DeleteTable", map[string]any{"TableName": "data181binary"})
	fixtureAdmin(t, f, "CreateTable", map[string]any{"TableName": "data181binary", "KeySchema": []any{map[string]string{"AttributeName": "replacement", "KeyType": "HASH"}}, "AttributeDefinitions": []any{map[string]string{"AttributeName": "replacement", "AttributeType": "S"}}, "BillingMode": "PAY_PER_REQUEST"})
	_, e := l.page(ctx, 181, "us-east-1", "data181binary", contract.DataOptions{Object: l.object, Limit: 2})
	if !errors.Is(e, ErrMetadataChanged) {
		t.Fatal("same-name replacement silently changed original", e)
	}
	if _, e = l.count(ctx, 181, "us-east-1", "data181binary"); !errors.Is(e, ErrMetadataChanged) {
		t.Fatal("count moved to replacement", e)
	}
	l.Close()
	l.Close()
	if l.reader != nil || l.client != nil || l.boundaries != nil || l.table != nil {
		t.Fatal("close retains resources")
	}
	saveEvidence(t, f, "native-data181-recreation", map[string]any{"original": p, "full": full, "replacement": json.RawMessage(fixtureAdmin(t, f, "DescribeTable", map[string]any{"TableName": "data181binary"})), "recreation_rejected": true, "close_releases_resources": true, "incarnation_guarantee": false})
}
