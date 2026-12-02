package influxdb

import (
	"context"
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

func dataNative(t *testing.T, cfg nativeCase, name string) (*Session, *dataLease) {
	t.Helper()
	// A rounded query-editor precision must not leak into generated data reads.
	cfg.Config.URLParams = "epoch=ms"
	s := sessionNative(t, cfg, 156, InfluxQL)
	lease, e := s.ReserveDataDocument(s.Namespace(cfg.Database).Object("table", name))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { lease.Close() })
	return s, lease.(*dataLease)
}
func dataValue(t *testing.T, page *contract.DataPage, row int, column string) contract.Cell {
	t.Helper()
	index := slices.Index(page.Columns, column)
	if index < 0 || row >= len(page.Rows) || page.Rows[row][index].Value == nil {
		t.Fatal("missing native cell", column)
	}
	return *page.Rows[row][index].Value
}
func TestNativeInfluxDataPagesFieldsAndMixedTypes(t *testing.T) {
	fixture := native(t)
	ctx := context.Background()
	for _, cfg := range fixture.Cases {
		t.Run(cfg.Name, func(t *testing.T) {
			s, l := dataNative(t, cfg, "grid156")
			runtime := l.Runtime()
			if !s.Capabilities().Documents || !runtime.Capabilities.Count || runtime.Saver != nil || runtime.Importer != nil || runtime.Capabilities.Keyset {
				t.Fatal("incorrect data capabilities")
			}
			options := contract.DataOptions{Object: l.object, Limit: 3}
			first, e := l.page(ctx, 156, cfg.Database, l.object.Name, options)
			if e != nil || len(first.Rows) != 3 || !first.HasMore || first.StableOrder || !first.LiveRead || first.Editable == nil || *first.Editable {
				t.Fatal("native page", e)
			}
			if e := l.SetNamespaceLabel("late label"); !errors.Is(e, ErrInvalid) {
				t.Fatal("active native document label rebound", e)
			}
			if _, e := l.page(ctx, 156, "foreign-database", l.object.Name, options); !errors.Is(e, ErrInvalid) {
				t.Fatal("foreign database accepted", e)
			}
			wrong := options
			wrong.Object.ProfileID++
			if _, e := l.page(ctx, 156, cfg.Database, l.object.Name, wrong); !errors.Is(e, ErrInvalid) {
				t.Fatal("foreign qualified object accepted", e)
			}
			if dataValue(t, first, 0, "time").Text != "2262-04-11T23:47:16.854775806Z" || dataValue(t, first, 0, "host").Text != "max" {
				t.Fatal("nanosecond maximum lost")
			}
			note := dataValue(t, first, 2, "note")
			if !note.Truncated || len([]rune(note.Text)) != 1024 {
				t.Fatal("bounded preview")
			}
			full, e := l.row(ctx, 156, cfg.Database, l.object.Name, *first.RowRefs[2])
			if e != nil || full.Values["note"].Text != strings.Repeat("猫😀", 1200) || !reflect.DeepEqual(full.PreviewSnapshot, first.RowSnapshots[2]) {
				t.Fatal("captured complete row", e)
			}
			chunk, e := l.chunk(ctx, 156, cfg.Database, l.object.Name, "note", *first.RowRefs[2], 1024, 1024)
			if e != nil || chunk.NextOffset != 2048 || chunk.TotalUnits != 2400 || !chunk.HasMore {
				t.Fatal("bounded original chunk", e)
			}
			if _, e = l.chunk(ctx, 156, cfg.Database, l.object.Name, "note", *first.RowRefs[2], 0, 1025); !errors.Is(e, ErrBounds) {
				t.Fatal("unbounded chunk", e)
			}
			full.Values["note"] = contract.DataValue{Text: "external modification"}
			again, e := l.row(ctx, 156, cfg.Database, l.object.Name, *first.RowRefs[2])
			if e != nil || again.Values["note"].Text != strings.Repeat("猫😀", 1200) {
				t.Fatal("mutable row cache", e)
			}
			options.Offset = 3
			options.Limit = 4
			second, e := l.page(ctx, 156, cfg.Database, l.object.Name, options)
			if e != nil || len(second.Rows) != 4 || second.HasMore {
				t.Fatal("second page", e)
			}
			if dataValue(t, second, 0, "time").Text != dataValue(t, second, 1, "time").Text || reflect.DeepEqual(second.RowRefs[0], second.RowRefs[1]) {
				t.Fatal("timestamp became unique identity")
			}
			exact := false
			for i := range second.Rows {
				exact = exact || dataValue(t, second, i, "integer").Text == "9007199254740993"
			}
			if !exact {
				t.Fatal("integer rounded")
			}
			if _, e = l.row(ctx, 156, cfg.Database, l.object.Name, *first.RowRefs[2]); !errors.Is(e, contract.ErrDataConflict) {
				t.Fatal("stale page accepted", e)
			}
			sibling, e := s.ReserveDataDocument(l.object)
			if e != nil {
				t.Fatal(e)
			}
			defer sibling.Close()
			if _, e = sibling.Runtime().RowReader(ctx, 156, cfg.Database, l.object.Name, *second.RowRefs[0]); !errors.Is(e, ErrInvalid) {
				t.Fatal("foreign document accepted", e)
			}
			forged := *second.RowRefs[0]
			forged.Values = [][]byte{[]byte(`{"Row":0}`)}
			if _, e = l.row(ctx, 156, cfg.Database, l.object.Name, forged); !errors.Is(e, ErrInvalid) {
				t.Fatal("forged observation accepted", e)
			}
			options.Offset = 99
			empty, e := l.page(ctx, 156, cfg.Database, l.object.Name, options)
			if e != nil || len(empty.Rows) != 0 || !slices.Equal(empty.Columns, first.Columns) {
				t.Fatal("empty metadata", e)
			}
			options.Offset = 0
			options.SortColumn = "time"
			options.Limit = 1
			ascending, e := l.page(ctx, 156, cfg.Database, l.object.Name, options)
			if e != nil || dataValue(t, ascending, 0, "time").Text != "1677-09-21T00:12:43.145224194Z" {
				t.Fatal("native ascending order", e)
			}
			for _, bad := range []contract.DataOptions{{Object: l.object, Limit: 1, UseKeyset: true}, {Object: l.object, Limit: 1, FilterColumn: "host", FilterValue: "a"}, {Object: l.object, Limit: 1, SortColumn: "integer"}} {
				if _, e = l.page(ctx, 156, cfg.Database, l.object.Name, bad); !errors.Is(e, contract.ErrUnsupported) {
					t.Fatal("invented native semantics", e)
				}
			}
			var extra = map[string]*contract.DataPage{}
			for _, name := range []string{"typed156", "ambiguous156", "测量\"名156"} {
				_, other := dataNative(t, cfg, name)
				p, e := other.page(ctx, 156, cfg.Database, name, contract.DataOptions{Object: other.object, Limit: 10, SortColumn: "time"})
				if e != nil {
					t.Fatal("native extended page", name, e)
				}
				extra[name] = p
			}
			typed := extra["typed156"]
			if len(typed.Rows) != 4 || dataValue(t, typed, 0, "value").Kind != contract.Boolean || dataValue(t, typed, 1, "value").Text != "9007199254740993" || dataValue(t, typed, 2, "value").Text != "later text" || dataValue(t, typed, 3, "value").Text != "2.75" {
				t.Fatal("mixed shard values lost or coerced")
			}
			ambiguous := extra["ambiguous156"]
			if dataValue(t, ambiguous, 0, "shared").Text != "field" || dataValue(t, ambiguous, 0, "shared [tag]").Text != "tag" {
				t.Fatal("tag/field collision lost")
			}
			if dataValue(t, extra["测量\"名156"], 0, "字段\"名").Text != "9" {
				t.Fatal("quoted identity")
			}
			if cfg.Config.Version == 2 {
				_, other := dataNative(t, cfg, "unsigned156")
				p, e := other.page(ctx, 156, cfg.Database, "unsigned156", contract.DataOptions{Object: other.object, Limit: 2})
				if e != nil || dataValue(t, p, 0, "value").Text != "18446744073709551615" {
					t.Fatal("unsigned native value", e)
				}
				extra["unsigned156"] = p
				flux := sessionNative(t, cfg, 156, Flux)
				if flux.Capabilities().Documents {
					t.Fatal("incomplete Flux table advertised")
				}
				if _, e = flux.ReserveDataDocument(flux.Namespace(cfg.Config.Database).Object("table", "grid156")); !errors.Is(e, contract.ErrUnsupported) {
					t.Fatal("Flux silently retargeted", e)
				}
			}
			evidence(t, fixture.Evidence, cfg.Name+"-data156-pages", map[string]any{"first": first, "second": second, "empty": empty, "ascending": ascending, "full": again, "chunk": chunk, "extra": extra})
			s.Close()
			if l.rows != nil || l.columns != nil || l.pageReceipt != "" || len(s.documents) != 0 {
				t.Fatal("closed data caches retained")
			}
		})
	}
}
func TestNativeInfluxDataCountAndExports(t *testing.T) {
	fixture := native(t)
	ctx := context.Background()
	for _, cfg := range fixture.Cases {
		t.Run(cfg.Name, func(t *testing.T) {
			for _, name := range []string{"grid156", "typed156", "ambiguous156"} {
				_, l := dataNative(t, cfg, name)
				expected := map[string]int64{"grid156": 7, "typed156": 4, "ambiguous156": 1}[name]
				count, e := l.count(ctx, 156, cfg.Database, name)
				if e != nil || count.Value != expected || count.ScopeHint == "" || count.Warning != "" {
					t.Fatal("native point count", name, e)
				}
				page, e := l.page(ctx, 156, cfg.Database, name, contract.DataOptions{Object: l.object, Limit: 2})
				if e != nil {
					t.Fatal(e)
				}
				var all, selected [][]contract.DataValue
				request := contract.DataExportRequest{Object: l.object, Options: contract.DataOptions{Object: l.object}, Fields: page.Columns}
				if e = l.exportStream(ctx, request, func(record contract.DataExportRecord) error { all = append(all, record.Values); return nil }); e != nil || int64(len(all)) != expected {
					t.Fatal("complete native export", name, e)
				}
				request.Rows = page.RowSnapshots
				if e = l.exportStream(ctx, request, func(record contract.DataExportRecord) error { selected = append(selected, record.Values); return nil }); e != nil || len(selected) != len(page.Rows) {
					t.Fatal("original selection export", e)
				}
				request = request.Clone()
				request.Rows[0].Original[0].Text = "forged"
				if e = l.exportStream(ctx, request, func(contract.DataExportRecord) error { t.Fatal("forged observation emitted"); return nil }); !errors.Is(e, contract.ErrDataConflict) {
					t.Fatal("forged export accepted", e)
				}
				evidence(t, fixture.Evidence, cfg.Name+"-data156-export-"+name, map[string]any{"count": count, "page": page, "all": all, "selected": selected})
			}
		})
	}
	cfg := fixture.Cases[0]
	_, l := dataNative(t, cfg, "bounds152")
	emitted := 0
	e := l.exportStream(ctx, contract.DataExportRequest{Object: l.object, Options: contract.DataOptions{Object: l.object}}, func(contract.DataExportRecord) error { emitted++; return nil })
	var failure *contract.DataExportError
	if !errors.As(e, &failure) || emitted != 0 || failure.NativeJSON == "" {
		t.Fatal("oversized export was partial success", e, emitted)
	}
	evidence(t, fixture.Evidence, "data156-export-bounds", failure)
}
func TestNativeInfluxDataOriginalCancellationAndClose(t *testing.T) {
	fixture := native(t)
	for _, mode := range []string{"loss", "cancel", "close", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			s, l := dataNative(t, fixture.Fault, "fault156_"+mode)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			options := contract.DataOptions{Object: l.object, Limit: 1}
			first, e := l.page(ctx, 156, fixture.Fault.Database, l.object.Name, options)
			if e != nil {
				t.Fatal(e)
			}
			options.Offset = 1
			done := make(chan error, 1)
			go func() { _, e := l.page(ctx, 156, fixture.Fault.Database, l.object.Name, options); done <- e }()
			until := time.Now().Add(20 * time.Second)
			for {
				if _, e := os.Stat(filepath.Join(fixture.Evidence, "forward-data-"+mode+".json")); e == nil {
					break
				}
				if time.Now().After(until) {
					t.Fatal("original read not forwarded")
				}
				time.Sleep(time.Millisecond)
			}
			switch mode {
			case "cancel":
				cancel()
			case "close":
				l.Close()
			case "disconnect":
				s.Close()
			}
			select {
			case e = <-done:
				if e == nil {
					t.Fatal("interrupted read accepted")
				}
			case <-time.After(20 * time.Second):
				t.Fatal("original executor did not acknowledge")
			}
			var failure *DataReadError
			if !errors.As(e, &failure) || failure.NativeJSON == "" {
				t.Fatal("original failed receipt lost", e)
			}
			if mode == "loss" || mode == "cancel" {
				if _, e = l.page(context.Background(), 156, fixture.Fault.Database, l.object.Name, options); !errors.Is(e, ErrRetired) {
					t.Fatal("failed page replayed", e)
				}
				count, e := l.count(context.Background(), 156, fixture.Fault.Database, l.object.Name)
				if e != nil || count.Value != 2 {
					t.Fatal("page cancellation poisoned count", e)
				}
				row, e := l.row(context.Background(), 156, fixture.Fault.Database, l.object.Name, *first.RowRefs[0])
				if e != nil || row.Values["note"].Text != "second" {
					t.Fatal("page cancellation replaced original fields", e)
				}
			}
			evidence(t, fixture.Evidence, "data156-"+mode, failure)
		})
	}
}

func TestNativeInfluxDataRejectsChangedObservation(t *testing.T) {
	fixture := native(t)
	for _, mode := range []string{"page", "count", "export", "missing"} {
		t.Run(mode, func(t *testing.T) {
			name := "schema_" + mode + "156"
			if mode == "missing" {
				name = "missing156"
			}
			_, l := dataNative(t, fixture.Fault, name)
			var err error
			emitted := 0
			switch mode {
			case "count":
				count, e := l.count(context.Background(), 156, fixture.Fault.Database, name)
				err = e
				if count != nil {
					t.Fatal("changed schema published count")
				}
			case "export":
				err = l.exportStream(context.Background(), contract.DataExportRequest{Object: l.object, Options: contract.DataOptions{Object: l.object}}, func(contract.DataExportRecord) error { emitted++; return nil })
			default:
				page, e := l.page(context.Background(), 156, fixture.Fault.Database, name, contract.DataOptions{Object: l.object, Limit: 10})
				err = e
				if page != nil {
					t.Fatal("changed native observation published page")
				}
			}
			if !errors.Is(err, contract.ErrDataConflict) || emitted != 0 {
				t.Fatal("native changed observation accepted", err, emitted)
			}
			var nativeJSON string
			var readFailure *DataReadError
			var exportFailure *contract.DataExportError
			if errors.As(err, &readFailure) {
				nativeJSON = readFailure.NativeJSON
			} else if errors.As(err, &exportFailure) {
				nativeJSON = exportFailure.NativeJSON
			}
			if nativeJSON == "" {
				t.Fatal("original change evidence missing")
			}
			evidence(t, fixture.Evidence, "data156-change-"+mode, map[string]any{"native_json": nativeJSON, "emitted": emitted, "conflict": true})
		})
	}
}
