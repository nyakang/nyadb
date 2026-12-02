package influxdb3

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

func influxDataLease(t *testing.T, s *Session, table string) *dataLease {
	t.Helper()
	l, e := s.ReserveDataDocument(s.Namespace("data149").Object("table", table))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	return l.(*dataLease)
}
func TestInfluxDB3NativeDataPagesAndCapturedFields(t *testing.T) {
	for _, mode := range []string{"http", "anonymous", "tls"} {
		t.Run(mode, func(t *testing.T) {
			s := nativeSession(t, mode, 149)
			l := influxDataLease(t, s, "cpu")
			ctx := context.Background()
			r := l.Runtime()
			if r.Saver != nil || r.Importer != nil || r.Exporter != nil || r.Capabilities.EditableTables || r.Capabilities.Keyset {
				t.Fatal("unsupported capability")
			}
			options := contract.DataOptions{Object: l.object, Limit: 1}
			first, e := l.page(ctx, 149, "data149", "cpu", options)
			if e != nil || len(first.Rows) != 1 || !first.HasMore || !first.LiveRead || first.StableOrder || *first.Editable {
				t.Fatal(e, first)
			}
			note := slices.Index(first.Columns, "note")
			integer := slices.Index(first.Columns, "integer")
			if note < 0 || integer < 0 {
				t.Fatal(first.Columns)
			}
			if !first.Rows[0][note].Truncated || len([]rune(first.Rows[0][note].Text)) != 1024 || !first.Rows[0][integer].Null {
				t.Fatal("long field or omitted NULL lost")
			}
			row, e := l.row(ctx, 149, "data149", "cpu", *first.RowRefs[0])
			if e != nil || row.Values["note"].Text != strings.Repeat("猫😀", 1200) || !reflect.DeepEqual(row.PreviewSnapshot, first.RowSnapshots[0]) {
				t.Fatal("original field", e)
			}
			chunk, e := l.chunk(ctx, 149, "data149", "cpu", "note", *first.RowRefs[0], 1024, 1024)
			if e != nil || len([]rune(chunk.Text)) != 1024 || chunk.TotalUnits != 2400 || chunk.NextOffset != 2048 || !chunk.HasMore {
				t.Fatal(e, chunk)
			}
			if _, e = l.chunk(ctx, 149, "data149", "cpu", "note", *first.RowRefs[0], 0, 1025); !errors.Is(e, ErrBounds) {
				t.Fatal(e)
			}
			// Mutations to the public projection cannot change the original observation.
			originalRow := row
			row.Values["note"] = contract.DataValue{Text: "changed"}
			first.Rows[0][note].Value.Text = "changed"
			again, e := l.row(ctx, 149, "data149", "cpu", *first.RowRefs[0])
			if e != nil || again.Values["note"].Text != strings.Repeat("猫😀", 1200) {
				t.Fatal("cache alias", e)
			}
			originalRow = again
			// Restore public preview only for independent evidence comparison.
			first.Rows[0][note].Value.Text = first.Rows[0][note].Text
			count, e := l.count(ctx, 149, "data149", "cpu")
			if e != nil || count.Value != 3 || count.NativeJSON == "" {
				t.Fatal(e, count)
			}
			options.Offset = 1
			options.Limit = 2
			second, e := l.page(ctx, 149, "data149", "cpu", options)
			if e != nil || len(second.Rows) != 2 || second.HasMore {
				t.Fatal(e, second)
			}
			timeIndex := slices.Index(second.Columns, "time")
			if second.Rows[0][timeIndex].Text != second.Rows[1][timeIndex].Text || reflect.DeepEqual(second.RowRefs[0], second.RowRefs[1]) {
				t.Fatal("time falsely used as unique row identity")
			}
			if _, e = l.row(ctx, 149, "data149", "cpu", *first.RowRefs[0]); !errors.Is(e, contract.ErrDataConflict) {
				t.Fatal("stale page accepted", e)
			}
			sibling := influxDataLease(t, s, "cpu")
			if _, e = sibling.row(ctx, 149, "data149", "cpu", *second.RowRefs[0]); !errors.Is(e, ErrInvalid) {
				t.Fatal("foreign document accepted", e)
			}
			forged := *second.RowRefs[0]
			forged.Values = append([][]byte(nil), forged.Values...)
			forged.Values[0] = []byte(`{"Row":0}`)
			if _, e = l.row(ctx, 149, "data149", "cpu", forged); !errors.Is(e, ErrInvalid) {
				t.Fatal("forged row accepted", e)
			}
			for _, bad := range []contract.DataOptions{{Object: l.object, Limit: 1, UseKeyset: true}, {Object: l.object, Limit: 1, FilterColumn: "site", FilterValue: "alpha"}, {Object: l.object, Limit: 1, SortColumn: "integer"}} {
				if _, e = l.page(ctx, 149, "data149", "cpu", bad); !errors.Is(e, contract.ErrUnsupported) {
					t.Fatal(e)
				}
			}
			if _, e = l.page(ctx, 149, "original146", "cpu", options); !errors.Is(e, ErrInvalid) {
				t.Fatal("cross database accepted", e)
			}
			options.Offset = 100
			empty, e := l.page(ctx, 149, "data149", "cpu", options)
			if e != nil || len(empty.Rows) != 0 || !slices.Equal(first.Columns, empty.Columns) {
				t.Fatal("empty read lost declared schema", e)
			}
			quoted := influxDataLease(t, s, "测量\"名")
			qp, e := quoted.page(ctx, 149, "data149", quoted.object.Name, contract.DataOptions{Object: quoted.object, Limit: 2})
			if e != nil || len(qp.Rows) != 1 {
				t.Fatal("qualified quote", e)
			}
			metadata, e := l.metadata(ctx, 149, "data149", "cpu")
			if e != nil || metadata.Editable {
				t.Fatal(e)
			}
			for _, col := range metadata.Columns {
				if col.Key != "" {
					t.Fatal("inferred primary key")
				}
			}
			evidence(t, "native149-data-"+mode, map[string]any{"first": first, "second": second, "empty": empty, "quoted": qp, "full": originalRow, "chunk": chunk, "count": count, "metadata": metadata})
			s.Close()
			if l.rows != nil || l.columns != nil || len(s.documents) != 0 {
				t.Fatal("close retained caches")
			}
			if _, e = l.page(ctx, 149, "data149", "cpu", options); !errors.Is(e, contract.ErrRevoked) {
				t.Fatal(e)
			}
		})
	}
}
func TestInfluxDB3NativeDataCancellationAndIndependentCount(t *testing.T) {
	cfg, secret := nativeConfig(t, "http")
	cfg.Endpoint = os.Getenv("NYADB_INFLUX3_FAULT_ENDPOINT")
	s, e := OpenScopedSession(context.Background(), 1491, cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	l := influxDataLease(t, s, "fault149-page")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, e := l.page(ctx, 1491, "data149", l.object.Name, contract.DataOptions{Object: l.object, Limit: 1})
		done <- e
	}()
	until := time.Now().Add(30 * time.Second)
	for {
		if _, e := os.Stat(filepath.Join(os.Getenv("NYADB_INFLUX3_EVIDENCE"), "fault149-page.json")); e == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal("original read missing")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("canceled page accepted")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("reader did not acknowledge")
	}
	if _, e = l.page(context.Background(), 1491, "data149", l.object.Name, contract.DataOptions{Object: l.object, Limit: 1}); !errors.Is(e, ErrRetired) {
		t.Fatal("page replayed", e)
	}
	count, e := l.count(context.Background(), 1491, "data149", l.object.Name)
	if e != nil || count.Value != 1 {
		t.Fatal("cancel poisoned independent count", e)
	}
	replacement := influxDataLease(t, s, "cpu")
	page, e := replacement.page(context.Background(), 1491, "data149", "cpu", contract.DataOptions{Object: replacement.object, Limit: 1})
	if e != nil {
		t.Fatal(e)
	}
	evidence(t, "native149-cancel", map[string]any{"count": count, "replacement": page, "original_reader_acknowledged": true, "failed_page_not_replayed": true})
	l.Close()
	if l.rows != nil || l.columns != nil {
		t.Fatal("closed reader retained cache")
	}
}
