package victoriametrics

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestVictoriaMetricsNativeDataWindowExportsAndOriginalSelections(t *testing.T) {
	cfg, _ := nativeConfig(t)
	s := nativeSession(t, 143, cfg)
	l := nativeDataLease(t, s, "native139_medium")
	ctx := context.Background()
	request := contract.DataExportRequest{Object: l.object, Options: contract.DataOptions{Object: l.object}}
	var records []contract.DataExportRecord
	if err := l.exportStream(ctx, request, func(r contract.DataExportRecord) error { records = append(records, r); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(records) != 20001 || records[0].Values[0].Kind != contract.Decimal || records[0].Values[1].Text != "2.75" {
		t.Fatal("window export truncated or changed native values", len(records))
	}
	evidence(t, "native143-window-records.json", records)

	large := nativeDataLease(t, s, "native142_large")
	page, err := large.page(ctx, 143, "metrics", large.object.Name, contract.DataOptions{Object: large.object, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	selected := contract.DataExportRequest{Object: large.object, Options: contract.DataOptions{Object: large.object}, Fields: []string{"long_label"}, Rows: page.RowSnapshots}
	var label string
	if err = large.exportStream(ctx, selected, func(r contract.DataExportRecord) error { label = r.Values[0].Text; return nil }); err != nil || label != strings.Repeat("猫😀", 1100) {
		t.Fatal("selected original label truncated", err)
	}
	// A caller cannot turn a signed original observation into different values.
	tampered := selected.Clone()
	tampered.Rows[0].Original[0].Text = "changed"
	calls := 0
	if err = large.exportStream(ctx, tampered, func(contract.DataExportRecord) error { calls++; return nil }); !errors.Is(err, contract.ErrDataConflict) || calls != 0 {
		t.Fatal("tampered observation exported", err, calls)
	}
	if _, err = large.page(ctx, 143, "metrics", large.object.Name, contract.DataOptions{Object: large.object, Limit: 1}); err != nil {
		t.Fatal(err)
	}
	if err = large.exportStream(ctx, selected, func(contract.DataExportRecord) error { calls++; return nil }); !errors.Is(err, contract.ErrDataConflict) || calls != 0 {
		t.Fatal("superseded observation exported", err)
	}
	sinkErr := errors.New("owned destination unavailable")
	err = l.exportStream(ctx, request, func(contract.DataExportRecord) error { calls++; return sinkErr })
	var failed *contract.DataExportError
	if !errors.Is(err, sinkErr) || !errors.As(err, &failed) || calls != 1 {
		t.Fatal("original sink failed without receipt", err, calls)
	}
	var receipt metricExportReceipt
	if decode([]byte(failed.NativeJSON), &receipt) != nil || !receipt.Query.ResponseComplete || receipt.Reason != "sink_failed" || receipt.RowsEmitted != 0 {
		t.Fatal("failed export receipt changed")
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	calls = 0
	err = l.exportStream(cancelCtx, request, func(contract.DataExportRecord) error { calls++; cancel(); return nil })
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal("cancellation replayed or continued", err, calls)
	}
	for _, fields := range [][]string{{"timestamp", "timestamp"}, {"absent_column"}} {
		bad := request.Clone()
		bad.Fields = fields
		calls = 0
		if err = l.exportStream(ctx, bad, func(contract.DataExportRecord) error { calls++; return nil }); !errors.Is(err, contract.ErrDataExportChanged) || calls != 0 {
			t.Fatal("invalid export projection", err)
		}
	}
	// The same original native values retain label collisions and missing labels.
	small := nativeDataLease(t, s, "native138_metric")
	var smallRecords []contract.DataExportRecord
	if err = small.exportRows(ctx, 143, "metrics", small.object.Name, contract.DataOptions{Object: small.object}, nil, func(values []contract.DataValue) error {
		smallRecords = append(smallRecords, contract.DataExportRecord{Values: values})
		return nil
	}); err != nil || len(smallRecords) != 3 {
		t.Fatal("small native export", err)
	}
	evidence(t, "native143-small-records.json", smallRecords)
	evidence(t, "native143-export.json", map[string]any{"window_rows": len(records), "complete_original_label": label, "original_failure": receipt, "cancel_acknowledged": true, "stale_and_tampered_rejected": true, "invalid_projection_rejected": true, "sink_not_retried": true})
}

func TestVictoriaMetricsNativeDataExportOriginalLossAndCancellation(t *testing.T) {
	cfg, secret := nativeConfig(t)
	cfg.Endpoint = os.Getenv("NYADB_VM_FAULT_ENDPOINT")
	for _, mode := range []string{"loss", "cancel", "close"} {
		t.Run(mode, func(t *testing.T) {
			s, err := OpenScopedSession(context.Background(), 1433, cfg, secret)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			l := nativeDataLease(t, s, "fault143-"+mode)
			request := contract.DataExportRequest{Object: l.object, Options: contract.DataOptions{Object: l.object}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- l.exportStream(ctx, request, func(contract.DataExportRecord) error { return errors.New("unexpected emitted row") })
			}()
			until := time.Now().Add(15 * time.Second)
			for {
				if _, err = os.Stat(filepath.Join(os.Getenv("NYADB_VM_EVIDENCE"), "fault143-"+mode+".json")); err == nil {
					break
				}
				if time.Now().After(until) {
					t.Fatal("original request not observed")
				}
				time.Sleep(time.Millisecond)
			}
			if mode == "cancel" {
				cancel()
			}
			if mode == "close" {
				l.Close()
			}
			select {
			case err = <-done:
			case <-time.After(15 * time.Second):
				t.Fatal("original export did not acknowledge")
			}
			var failure *contract.DataExportError
			if err == nil || !errors.As(err, &failure) {
				t.Fatal("missing original export failure", err)
			}
			var receipt metricExportReceipt
			if decode([]byte(failure.NativeJSON), &receipt) != nil || !receipt.Query.Submitted || receipt.Query.ResponseComplete || receipt.RowsEmitted != 0 {
				t.Fatal("interrupted receipt changed", failure.NativeJSON)
			}
			if err = l.exportStream(context.Background(), request, func(contract.DataExportRecord) error { return nil }); err == nil {
				t.Fatal("retired export replay accepted")
			}
			cfgDirect, _ := nativeConfig(t)
			fresh := nativeSession(t, 1434, cfgDirect)
			freshLease := nativeDataLease(t, fresh, "native138_metric")
			count := 0
			if err = freshLease.exportRows(context.Background(), 1434, "metrics", freshLease.object.Name, contract.DataOptions{Object: freshLease.object}, nil, func([]contract.DataValue) error { count++; return nil }); err != nil || count != 3 {
				t.Fatal("explicit new lease failed", err, count)
			}
			evidence(t, "native143-"+mode+".json", map[string]any{"original": receipt, "original_reader_returned": true, "retired_not_replayed": true, "explicit_new_lease": true})
		})
	}
}
