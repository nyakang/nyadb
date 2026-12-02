package victoriametrics

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func nativeDataLease(t *testing.T, s *Session, name string) *dataLease {
	t.Helper()
	lease, e := s.ReserveDataDocument(s.namespace().Object("metric", name))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { lease.Close() })
	return lease.(*dataLease)
}
func TestVictoriaMetricsNativeDataPagesSamplesAndOriginalFields(t *testing.T) {
	cfg, _ := nativeConfig(t)
	session := nativeSession(t, 142, cfg)
	lease := nativeDataLease(t, session, "native138_metric")
	ctx := context.Background()
	runtime := lease.Runtime()
	if runtime.Capabilities.EditableTables || runtime.Capabilities.Keyset || runtime.Saver != nil || runtime.Importer != nil || runtime.Exporter == nil || !runtime.Capabilities.Export {
		t.Fatal("unsupported capability")
	}
	options := contract.DataOptions{Object: lease.object, Limit: 2}
	first, e := runtime.AdvancedLoader(ctx, 142, "metrics", lease.object.Name, options)
	if e != nil || len(first.Rows) != 2 || !first.HasMore || !first.LiveRead || first.StableOrder || first.Editable == nil || *first.Editable || first.NativeReadJSON == "" || len(first.Columns) != 8 || first.Columns[0] != "sample_timestamp_2" {
		t.Fatal("native page", e, first)
	}
	var receipt struct {
		Object contract.ObjectRef
		Query  Receipt
	}
	if json.Unmarshal([]byte(first.NativeReadJSON), &receipt) != nil || !receipt.Query.ResponseComplete {
		t.Fatal("native receipt")
	}
	captured, e := runtime.RowReader(ctx, 142, "metrics", lease.object.Name, *first.RowRefs[0])
	if e != nil || !reflect.DeepEqual(captured.PreviewSnapshot, first.RowSnapshots[0]) {
		t.Fatal("original row", e)
	}
	before := captured.Values[first.Columns[1]]
	first.Rows[0][1].Value.Text = "mutated"
	first.Rows[0][1].Text = "mutated"
	captured, e = runtime.RowReader(ctx, 142, "metrics", lease.object.Name, *first.RowRefs[0])
	if e != nil || !reflect.DeepEqual(captured.Values[first.Columns[1]], before) {
		t.Fatal("published row aliased cache", e)
	}
	count, e := runtime.CountObservation(ctx, 142, "metrics", lease.object.Name)
	if e != nil || count.Value != 3 || count.NativeJSON == "" {
		t.Fatal("series count used as sample count", e, count)
	}
	options.Offset = 2
	second, e := runtime.AdvancedLoader(ctx, 142, "metrics", lease.object.Name, options)
	if e != nil || len(second.Rows) != 1 || second.HasMore {
		t.Fatal("offset page", e)
	}
	if _, e = runtime.RowReader(ctx, 142, "metrics", lease.object.Name, *first.RowRefs[0]); !errors.Is(e, contract.ErrDataConflict) {
		t.Fatal("superseded response reference accepted", e)
	}
	sibling := nativeDataLease(t, session, lease.object.Name)
	if _, e = sibling.row(ctx, 142, "metrics", lease.object.Name, *second.RowRefs[0]); !errors.Is(e, ErrInvalid) {
		t.Fatal("foreign document reference accepted", e)
	}
	for _, bad := range []contract.DataOptions{{Object: lease.object, Limit: 2, SortColumn: "value"}, {Object: lease.object, Limit: 2, FilterColumn: "site", FilterValue: "second"}, {Object: lease.object, Limit: 2, UseKeyset: true}} {
		if _, e = runtime.AdvancedLoader(ctx, 142, "metrics", lease.object.Name, bad); !errors.Is(e, contract.ErrUnsupported) {
			t.Fatal("unsupported SQL semantics", e)
		}
	}
	large := nativeDataLease(t, session, "native142_large")
	page, e := large.page(ctx, 142, "metrics", large.object.Name, contract.DataOptions{Object: large.object, Limit: 5})
	if e != nil || len(page.Rows) != 1 {
		t.Fatal(e)
	}
	index := -1
	for i, name := range page.Columns {
		if name == "long_label" {
			index = i
		}
	}
	if index < 0 || !page.Rows[0][index].Truncated || len([]rune(page.Rows[0][index].Text)) != 1024 {
		t.Fatal("bounded native label preview")
	}
	chunk, e := large.chunk(ctx, 142, "metrics", large.object.Name, "long_label", *page.RowRefs[0], 1024, 1024)
	if e != nil || len([]rune(chunk.Text)) != 1024 || chunk.NextOffset != 2048 || chunk.TotalUnits != 2200 || !chunk.HasMore {
		t.Fatal(e, chunk)
	}
	full, e := large.row(ctx, 142, "metrics", large.object.Name, *page.RowRefs[0])
	if e != nil || full.Values["long_label"].Text != strings.Repeat("猫😀", 1100) || !reflect.DeepEqual(full.PreviewSnapshot, page.RowSnapshots[0]) {
		t.Fatal("original label tail lost", e)
	}
	if _, e = large.chunk(ctx, 142, "metrics", large.object.Name, "long_label", *page.RowRefs[0], 0, 1025); !errors.Is(e, ErrBounds) {
		t.Fatal(e)
	}
	empty := nativeDataLease(t, session, "absent142_metric")
	emptyPage, e := empty.page(ctx, 142, "metrics", empty.object.Name, contract.DataOptions{Object: empty.object, Limit: 2})
	if e != nil || len(emptyPage.Rows) != 0 || emptyPage.HasMore {
		t.Fatal(e)
	}
	zero, e := empty.count(ctx, 142, "metrics", empty.object.Name)
	if e != nil || zero.Value != 0 {
		t.Fatal("empty metric count", e, zero)
	}

	medium := nativeDataLease(t, session, "native139_medium")
	mediumPage, e := medium.page(ctx, 142, "metrics", medium.object.Name, contract.DataOptions{Object: medium.object, Offset: 20000, Limit: 2})
	if e != nil || len(mediumPage.Rows) != 1 || mediumPage.HasMore || mediumPage.Rows[0][1].Text != "2.75" {
		t.Fatal("native range offset after 10000 samples", e)
	}
	mediumCount, e := medium.count(ctx, 142, "metrics", medium.object.Name)
	if e != nil || mediumCount.Value != 20001 {
		t.Fatal("sample count truncated to grid bound", e, mediumCount)
	}
	metadata, e := lease.metadata(ctx, 142, "metrics", lease.object.Name)
	if e != nil || metadata.Incarnation != "" || metadata.Editable {
		t.Fatal("invented metric identity", e)
	}
	info, e := lease.info(ctx, 142, "metrics", lease.object.Name)
	if e != nil || info.Engine != "VictoriaMetrics" || info.EstimatedRows != nil {
		t.Fatal("series count advertised as row count", e)
	}
	evidence(t, "native142-data.json", map[string]any{"first_receipt": receipt, "medium_count": mediumCount, "medium_page": mediumPage, "sample_count": count, "large_page": page, "large_full": full, "empty_count": zero, "no_mutation": true, "original_field_response": true, "superseded_ref_rejected": true, "document_isolation": true, "full_value_and_preview_match": true})
	session.Close()
	if lease.rows != nil || lease.columns != nil || len(session.documents) != 0 {
		t.Fatal("close kept data caches")
	}
	if _, e = runtime.AdvancedLoader(ctx, 142, "metrics", lease.object.Name, options); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal(e)
	}
}

func TestVictoriaMetricsNativeDataCancellationWaitsForOriginalRead(t *testing.T) {
	cfg, _ := nativeConfig(t)
	cfg.Endpoint = os.Getenv("NYADB_VM_FAULT_ENDPOINT")
	session := nativeSession(t, 1421, cfg)
	lease := nativeDataLease(t, session, "fault142-page")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, e := lease.page(ctx, 1421, "metrics", lease.object.Name, contract.DataOptions{Object: lease.object, Limit: 2})
		done <- e
	}()
	until := time.Now().Add(15 * time.Second)
	for {
		if _, e := os.Stat(filepath.Join(os.Getenv("NYADB_VM_EVIDENCE"), "fault142-page.json")); e == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal("original data read not observed")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("canceled original read accepted")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("original data reader did not acknowledge")
	}
	if _, e := lease.page(context.Background(), 1421, "metrics", lease.object.Name, contract.DataOptions{Object: lease.object, Limit: 2}); !errors.Is(e, ErrRetired) {
		t.Fatal("failed page silently reconnected", e)
	}
	count, e := lease.count(context.Background(), 1421, "metrics", lease.object.Name)
	if e != nil || count.Value != 1 {
		t.Fatal("page cancel poisoned independent count", e)
	}
	lease.Close()
	if lease.rows != nil || lease.columns != nil {
		t.Fatal("closed cache")
	}
	evidence(t, "native142-cancel.json", map[string]any{"original_reader_returned": true, "failed_page_requires_reopen": true, "independent_count": count})
}
