package victoriametrics

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func nativeSession(t *testing.T, id int64, cfg connections.VictoriaMetricsConfig) *Session {
	t.Helper()
	_, secret := nativeConfig(t)
	s, e := OpenScopedSession(context.Background(), id, cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func nativeLease(t *testing.T, s *Session, id uint64) contract.QueryLease {
	t.Helper()
	l, e := s.ReserveQuery(id)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(l.Release)
	return l
}
func resultReceipt(t *testing.T, r contract.SQLResult) queryReceipt {
	t.Helper()
	var value queryReceipt
	if e := json.Unmarshal([]byte(r.NativeJSON), &value); e != nil {
		t.Fatal(e)
	}
	return value
}
func TestVictoriaMetricsNativeSessionMetadataAndQueryProjection(t *testing.T) {
	cfg, _ := nativeConfig(t)
	s := nativeSession(t, 139, cfg)
	ctx := context.Background()
	names, e := s.Namespaces(ctx)
	if e != nil || len(names) != 1 || names[0].Ref != (contract.NamespaceRef{ProfileID: 139}) || names[0].Label != "metrics" {
		t.Fatal(e, names)
	}
	if s.Namespace("metrics") != names[0].Ref || s.Namespace("foreign") != (contract.NamespaceRef{}) || s.Capabilities().EditableTables || !s.Capabilities().Documents || !s.Capabilities().Query {
		t.Fatal("incorrect scope/capabilities")
	}
	for _, bad := range []contract.NamespaceRef{{ProfileID: 140}, {ProfileID: 139, Catalog: "metrics"}, {ProfileID: 139, Schema: "select/42"}} {
		if _, e = s.Browse(ctx, bad); !errors.Is(e, ErrInvalid) {
			t.Fatal("foreign scope accepted", e)
		}
	}
	objects, e := s.Browse(ctx, names[0].Ref)
	if e != nil {
		t.Fatal(e)
	}
	i := slices.IndexFunc(objects, func(o contract.DBObject) bool { return o.Name == "native138_metric" })
	if i < 0 {
		t.Fatal(objects)
	}
	object := objects[i]
	if object.RowsEstimate != nil || object.Definition != "" || object.Ref.Kind != "metric" {
		t.Fatal("invented row count or DDL", object)
	}
	structure, e := s.TableMetadata(ctx, object.Ref)
	if e != nil || structure.Incarnation != "" || structure.Editable || structure.EstimatedRows != nil || len(structure.Columns) != 8 || structure.Columns[0].Name != "sample_timestamp_2" {
		t.Fatal(e, structure)
	}
	l := nativeLease(t, s, 1)
	if e = l.Preconnect(ctx); e != nil {
		t.Fatal(e)
	}
	if _, e = s.ReserveQuery(1); !errors.Is(e, ErrInvalid) {
		t.Fatal("duplicate document accepted")
	}
	source := "native138_metric[1h]"
	r, e := l.Execute(ctx, "metrics", source)
	if e != nil || len(r.Sets) != 2 || len(r.Sets[0].Rows) != 3 || len(r.Steps) != 1 || r.Steps[0].SQL != source || r.Steps[0].State != "completed" {
		t.Fatal(e, r)
	}
	receipt := resultReceipt(t, r)
	if receipt.Namespace != names[0].Ref || receipt.Document != 1 || !receipt.Current.ResponseComplete || r.Recovery != nil {
		t.Fatal(receipt)
	}
	exact := false
	for _, row := range r.Sets[0].Rows {
		if row[1].Text == "9007199254740992" {
			exact = true
		}
		if row[0].Kind != contract.Decimal {
			t.Fatal("timestamp lost decimal token")
		}
	}
	if !exact {
		t.Fatal("native sample lost")
	}
	if _, e = l.Execute(ctx, "foreign", source); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	calls, headers := 0, 0
	streamed, e := l.ExecuteStream(ctx, "", source, func(_ int, cols []contract.Column, cells []contract.Cell) error {
		calls++
		cols[0].Name = "mutated"
		if cells == nil {
			headers++
		} else {
			cells[0].Text = "mutated"
		}
		return nil
	})
	if e != nil || calls != 6 || headers != 2 || streamed.Sets[0].Columns[0].Name == "mutated" || streamed.Sets[0].Rows[0][0].Text == "mutated" {
		t.Fatal(e, calls)
	}
	evidence(t, "native139-session.json", map[string]any{"namespaces": names, "objects": objects, "structure": structure, "query": r, "native_sample_preserved": exact, "no_metric_incarnation": true, "cloned_sink_values": true, "scope_rejected": true})
	l.Release()
	if _, e = l.Execute(ctx, "", source); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Browse(ctx, names[0].Ref); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal(e)
	}
}
func TestVictoriaMetricsNativeSessionErrorReceiptBoundsAndSinkFailure(t *testing.T) {
	cfg, _ := nativeConfig(t)
	s := nativeSession(t, 1391, cfg)
	l := nativeLease(t, s, 2)
	ctx := context.Background()
	bad, e := l.Execute(ctx, "", "bad(")
	if e == nil || len(bad.Sets) != 1 || bad.Steps[0].State != "failed" || !resultReceipt(t, bad).Current.ResponseComplete || bad.Recovery != nil {
		t.Fatal("native error dropped", e)
	}
	// Query stays below the client100000-row limit but exceeds workspace10000.
	bounded, e := l.Execute(ctx, "", "native139_medium[1h]")
	if !errors.Is(e, ErrBounds) || len(bounded.Sets) != 1 || !resultReceipt(t, bounded).Current.ResponseComplete || bounded.Steps[0].State != "failed" {
		t.Fatal("bounded grid lost receipt", e, len(bounded.Sets))
	}
	if e = l.(contract.QueryLeaseStatus).CheckQueryLease(); e != nil {
		t.Fatal("projection retired lease", e)
	}
	marker := errors.New("original sink failure")
	calls := 0
	sinkResult, e := l.ExecuteStream(ctx, "", "native138_metric[1h]", func(int, []contract.Column, []contract.Cell) error { calls++; return marker })
	if !errors.Is(e, marker) || calls != 1 || sinkResult.Steps[0].State != "failed" || !resultReceipt(t, sinkResult).Current.ResponseComplete {
		t.Fatal(e, calls)
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	calls = 0
	cancelResult, e := l.ExecuteStream(cancelCtx, "", "native138_metric[1h]", func(int, []contract.Column, []contract.Cell) error { calls++; cancel(); return nil })
	if !errors.Is(e, context.Canceled) || calls != 1 || !resultReceipt(t, cancelResult).Current.ResponseComplete {
		t.Fatal("sink cancellation ignored", e, calls)
	}
	corrected, e := l.Execute(ctx, "", "42")
	if e != nil || len(corrected.Sets) != 2 {
		t.Fatal(e)
	}
	evidence(t, "native139-errors.json", map[string]any{"native_error": bad, "bounded": bounded, "sink_failure": sinkResult, "sink_canceled": cancelResult, "complete_receipts_retained": true, "sink_stops_once": true, "lease_remains_usable": true})
}
func TestVictoriaMetricsNativeSessionOriginalCancellationAndReplacement(t *testing.T) {
	for _, mode := range []string{"loss", "cancel", "release", "replace", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			cfg, _ := nativeConfig(t)
			cfg.Endpoint = os.Getenv("NYADB_VM_FAULT_ENDPOINT")
			s := nativeSession(t, 1392, cfg)
			l := nativeLease(t, s, 3)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type outcome struct {
				r contract.SQLResult
				e error
			}
			done := make(chan outcome, 1)
			go func() {
				r, e := l.Execute(ctx, "", "label_set(native138_metric,\"fault\",\"fault139-"+mode+"\")")
				done <- outcome{r, e}
			}()
			deadline := time.Now().Add(10 * time.Second)
			for {
				if _, e := os.Stat(filepath.Join(os.Getenv("NYADB_VM_EVIDENCE"), "fault139-"+mode+".json")); e == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("original read not observed")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if mode != "loss" {
				if e := l.Preconnect(context.Background()); !errors.Is(e, ErrBusy) {
					t.Fatal("original worker overlap", e)
				}
			}
			var next contract.QueryLease
			if mode == "cancel" {
				cancel()
			}
			if mode == "release" {
				l.Release()
			}
			if mode == "disconnect" {
				s.Close()
			}
			if mode == "replace" {
				var e error
				next, e = l.Replace()
				if e != nil {
					t.Fatal(e)
				}
				defer next.Release()
			}
			var got outcome
			select {
			case got = <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("reader not acknowledged")
			}
			if !errors.Is(got.e, contract.ErrSQLSessionLost) || got.r.Recovery != nil || resultReceipt(t, got.r).Current.ResponseComplete || got.r.Steps[0].State != "interrupted" {
				t.Fatal(got.e, got.r)
			}
			blocked, e := l.Execute(context.Background(), "", "42")
			if e == nil || blocked.NativeJSON != "" {
				t.Fatal("old lease resubmitted", e)
			}
			if mode == "loss" || mode == "cancel" {
				next, e = l.Replace()
				if e != nil {
					t.Fatal(e)
				}
				defer next.Release()
			}
			if mode == "release" {
				next = nativeLease(t, s, 3)
			}
			if mode == "disconnect" {
				direct, _ := nativeConfig(t)
				replacement := nativeSession(t, 1392, direct)
				next = nativeLease(t, replacement, 3)
			}
			recovered, e := next.Execute(context.Background(), "", "native138_metric[1h]")
			if e != nil || len(recovered.Sets[0].Rows) != 3 {
				t.Fatal(e, recovered)
			}
			evidence(t, "native139-"+mode+".json", map[string]any{"original": got.r, "recovered": recovered, "original_reader_returned": true, "old_lease_revoked": true, "explicit_recovery_no_replay": true, "no_unknown_write": true})
		})
	}
}
func TestVictoriaMetricsNativeSessionCapturedTLSAndLeaseLimit(t *testing.T) {
	cfg, _ := nativeConfig(t)
	cfg.Endpoint = os.Getenv("NYADB_VM_TLS_ENDPOINT")
	cfg.APIPath = "/owned/prometheus"
	cfg.TLSMode = "verify-full"
	raw, e := os.ReadFile(os.Getenv("NYADB_VM_CA"))
	if e != nil {
		t.Fatal(e)
	}
	cfg.CAFile = filepath.Join(t.TempDir(), "ca.pem")
	if e = os.WriteFile(cfg.CAFile, raw, 0600); e != nil {
		t.Fatal(e)
	}
	s := nativeSession(t, 1393, cfg)
	if e = os.WriteFile(cfg.CAFile, []byte("replaced"), 0600); e != nil {
		t.Fatal(e)
	}
	l := nativeLease(t, s, 4)
	r, e := l.Execute(context.Background(), "", "native138_metric[1h]")
	if e != nil || len(r.Sets[0].Rows) != 3 {
		t.Fatal("lease reread certificate path", e)
	}
	next, e := l.Replace()
	if e != nil {
		t.Fatal(e)
	}
	defer next.Release()
	again, e := next.Execute(context.Background(), "", "42")
	if e != nil {
		t.Fatal(e)
	}
	_, secret := nativeConfig(t)
	other, e := OpenScopedSession(context.Background(), 1394, cfg, secret)
	if e == nil || other != nil {
		t.Fatal("new session reused old certificate bytes")
	}
	for i := uint64(5); i < 36; i++ {
		nativeLease(t, s, i)
	}
	if _, e = s.ReserveQuery(100); !errors.Is(e, contract.ErrSQLSessionLimit) {
		t.Fatal("lease limit", e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	if len(s.leases) != 0 || s.secret != "" || s.tlsConfig != nil {
		t.Fatal("session retained caches")
	}
	if _, e = next.Replace(); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal(e)
	}
	if !strings.Contains(resultReceipt(t, r).Current.Path, "/owned/") {
		t.Fatal("original prefix lost")
	}
	evidence(t, "native139-tls.json", map[string]any{"original": r, "replacement": again, "captured_session_ca": true, "lease_limit": true, "close_releases_caches": true})
}
