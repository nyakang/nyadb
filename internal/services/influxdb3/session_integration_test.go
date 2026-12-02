package influxdb3

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/nyakang/nyadb/internal/db/contract"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func nativeSession(t *testing.T, mode string, id int64) *Session {
	t.Helper()
	cfg, secret := nativeConfig(t, mode)
	s, e := OpenScopedSession(context.Background(), id, cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func TestInfluxDB3NativeSessionQualifiedMetadataAndProjection(t *testing.T) {
	for _, mode := range []string{"http", "anonymous", "tls"} {
		t.Run(mode, func(t *testing.T) {
			s := nativeSession(t, mode, 147)
			ctx := context.Background()
			names, e := s.Namespaces(ctx)
			if e != nil {
				t.Fatal(e)
			}
			n := s.Namespace("original146")
			if n != (contract.NamespaceRef{ProfileID: 147, Catalog: "original146", Schema: "iox"}) {
				t.Fatal(n)
			}
			found := false
			for _, name := range names {
				found = found || name.Ref == n
			}
			if !found {
				t.Fatal(names)
			}
			objects, e := s.Browse(ctx, n)
			if e != nil || len(objects) != 1 || objects[0].Ref != n.Object("table", "cpu") {
				t.Fatal(objects, e)
			}
			structure, e := s.TableMetadata(ctx, objects[0].Ref)
			if e != nil || len(structure.Columns) != 6 || len(structure.Indexes) != 0 {
				t.Fatal(e)
			}
			wrong := n
			wrong.ProfileID++
			if _, e = s.Browse(ctx, wrong); !errors.Is(e, ErrInvalid) {
				t.Fatal("cross-profile metadata accepted")
			}
			wrong = n
			wrong.Schema = "system"
			if _, e = s.Browse(ctx, wrong); !errors.Is(e, ErrInvalid) {
				t.Fatal("cross-schema metadata accepted")
			}
			lease, e := s.ReserveQuery(1)
			if e != nil {
				t.Fatal(e)
			}
			defer lease.Release()
			result, e := lease.Execute(ctx, "original146", "SELECT * FROM cpu ORDER BY time")
			if e != nil || len(result.Sets) != 2 || len(result.Sets[0].Rows) != 2 {
				t.Fatal(e)
			}
			indices := map[string]int{}
			for i, col := range result.Sets[0].Columns {
				indices[col.Name] = i
			}
			for i, want := range []string{"9007199254740993", "9223372036854775807"} {
				cell := result.Sets[0].Rows[i][indices["integer"]]
				if cell.Kind != contract.Integer || cell.Text != want {
					t.Fatal("original integer projected incorrectly")
				}
			}
			if result.Sets[0].Rows[0][indices["enabled"]].Kind != contract.Boolean || !strings.Contains(result.Sets[0].Rows[1][indices["time"]].Text, ".123456789") {
				t.Fatal("native type lost")
			}
			var receipt queryReceipt
			if json.Unmarshal([]byte(result.NativeJSON), &receipt) != nil || receipt.Namespace != n || receipt.Document != 1 || !receipt.Current.ResponseComplete {
				t.Fatal("original receipt identity lost")
			}
			empty, e := lease.Execute(ctx, "original146", "SELECT * FROM cpu WHERE false")
			if e != nil || len(empty.Sets) != 2 || len(empty.Sets[0].Columns) != 0 || len(empty.Sets[0].Rows) != 0 {
				t.Fatal("empty response invented schema", e)
			}
			nulls, e := lease.Execute(ctx, "original146", "SELECT CAST(NULL AS BIGINT) AS empty, 18446744073709551615::BIGINT UNSIGNED AS big")
			if e != nil || len(nulls.Sets[0].Columns) != 1 || nulls.Sets[0].Rows[0][0].Text != "18446744073709551615" {
				t.Fatal("omitted fields or unsigned integer lost", e)
			}
			alternate, e := lease.Execute(ctx, "alternate147", "SELECT * FROM cpu ORDER BY time")
			if e != nil || len(alternate.Sets[0].Rows) != 1 {
				t.Fatal("alternate database query", e)
			}
			var alternateReceipt queryReceipt
			if json.Unmarshal([]byte(alternate.NativeJSON), &alternateReceipt) != nil || alternateReceipt.Namespace != s.Namespace("alternate147") {
				t.Fatal("alternate database receipt lost identity")
			}
			originalAgain, e := lease.Execute(ctx, "original146", "SELECT * FROM cpu ORDER BY time")
			if e != nil || len(originalAgain.Sets[0].Rows) != 2 {
				t.Fatal("explicit database retargeted original request", e)
			}
			nested, e := lease.Execute(ctx, "original146", "SELECT 1.25e-20 AS fraction, [1,2] AS numbers")
			if e != nil || len(nested.Sets[0].Rows) != 1 {
				t.Fatal("native structured values", e)
			}
			for i, col := range nested.Sets[0].Columns {
				cell := nested.Sets[0].Rows[0][i]
				if col.Name == "numbers" && (cell.Kind != contract.JSON || cell.Text != "[1,2]") {
					t.Fatal("native array lost", cell)
				}
				if col.Name == "fraction" && cell.Kind != contract.Decimal {
					t.Fatal("native decimal lost", cell)
				}
			}
			caps := s.Capabilities()
			if caps.EditableTables || caps.Import || !caps.Documents {
				t.Fatal("unimplemented capabilities published")
			}
			evidence(t, "native147-session-"+mode, map[string]any{"alternate": alternate, "original_again": originalAgain, "nested": nested, "namespace": n, "namespaces": names, "objects": objects, "structure": structure, "result": result, "empty": empty, "nulls": nulls, "cross_profile_rejected": true, "cross_schema_rejected": true, "time_unique_key_not_inferred": true})
		})
	}
}
func TestInfluxDB3NativeSessionErrorsBoundsSinkAndLeaseLifecycle(t *testing.T) {
	s := nativeSession(t, "http", 147)
	ctx := context.Background()
	l, e := s.ReserveQuery(2)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Release()
	native, e := l.Execute(ctx, "original146", "invalid query")
	if e == nil || len(native.Sets) != 1 || len(native.Steps) != 1 || native.Steps[0].State != "failed" {
		t.Fatal("native failure receipt missing", e)
	}
	bounded, e := l.Execute(ctx, "original146", "SELECT unnest(range(0, 10001)) AS n")
	if !errors.Is(e, ErrBounds) || len(bounded.Sets) != 1 || bounded.NativeJSON == "" {
		t.Fatal("projection bound lost complete receipt", e)
	}
	calls := 0
	stop := errors.New("original sink stopped")
	sinkResult, e := l.ExecuteStream(ctx, "original146", "SELECT * FROM cpu ORDER BY time", func(index int, columns []contract.Column, row []contract.Cell) error {
		calls++
		if len(columns) > 0 {
			columns[0].Name = "mutated sink"
		}
		if len(row) > 0 {
			row[0].Text = "mutated sink"
			return stop
		}
		return nil
	})
	if !errors.Is(e, stop) || calls != 2 || sinkResult.Sets[0].Columns[0].Name == "mutated sink" || sinkResult.Sets[0].Rows[0][0].Text == "mutated sink" {
		t.Fatal("sink replayed or mutated original result", e)
	}
	fresh, e := l.Execute(ctx, "original146", "SELECT 1")
	if e != nil {
		t.Fatal("sink error retired native connection", e)
	}
	if _, e = s.ReserveQuery(2); e == nil {
		t.Fatal("duplicate document lease")
	}
	leases := []contract.QueryLease{l}
	for id := uint64(3); id <= 33; id++ {
		lease, e := s.ReserveQuery(id)
		if e != nil {
			t.Fatal(e)
		}
		leases = append(leases, lease)
	}
	if _, e = s.ReserveQuery(34); !errors.Is(e, contract.ErrSQLSessionLimit) {
		t.Fatal("lease cap ignored", e)
	}
	for _, lease := range leases {
		lease.Release()
	}
	if _, e = l.Execute(ctx, "original146", "SELECT 1"); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal("released lease executed", e)
	}
	if _, e = l.Replace(); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal("released lease replaced", e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	s.Close()
	if _, e = s.ReserveQuery(40); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal("closed session reconnected")
	}
	evidence(t, "native147-lifecycle", map[string]any{"native_error": native, "projection_bound": bounded, "sink_result": sinkResult, "fresh_after_sink": fresh, "sink_calls": calls, "lease_cap": 32, "released_not_replayed": true, "close_idempotent": true})
}
func TestInfluxDB3NativeSessionOriginalCancellationAndReplacement(t *testing.T) {
	for _, mode := range []string{"loss", "cancel", "release", "replace", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			cfg, secret := nativeConfig(t, "http")
			cfg.Endpoint = os.Getenv("NYADB_INFLUX3_FAULT_ENDPOINT")
			s, e := OpenScopedSession(context.Background(), 147, cfg, secret)
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			l, e := s.ReserveQuery(3)
			if e != nil {
				t.Fatal(e)
			}
			defer l.Release()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type result struct {
				Out contract.SQLResult
				Err error
			}
			done := make(chan result, 1)
			go func() {
				out, e := l.Execute(ctx, "original146", "/* fault147-"+mode+" */ SELECT * FROM cpu ORDER BY time")
				done <- result{out, e}
			}()
			path := filepath.Join(os.Getenv("NYADB_INFLUX3_EVIDENCE"), "fault147-"+mode+".json")
			end := time.Now().Add(45 * time.Second)
			for time.Now().Before(end) {
				if _, e := os.Stat(path); e == nil {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			if _, e := os.Stat(path); e != nil {
				t.Fatal("original native read not observed")
			}
			settled := make(chan error, 1)
			var replacement contract.QueryLease
			switch mode {
			case "cancel":
				cancel()
			case "release":
				go func() { l.Release(); settled <- nil }()
			case "replace":
				go func() { var e error; replacement, e = l.Replace(); settled <- e }()
			case "disconnect":
				go func() { settled <- s.Close() }()
			}
			var original result
			select {
			case original = <-done:
			case <-time.After(15 * time.Second):
				t.Fatal("native reader did not acknowledge")
			}
			if !errors.Is(original.Err, contract.ErrSQLSessionLost) || len(original.Out.Steps) != 1 || original.Out.Steps[0].State != "interrupted" || original.Out.NativeJSON == "" {
				t.Fatal("interrupted receipt lost", original.Err)
			}
			if mode == "release" || mode == "replace" || mode == "disconnect" {
				select {
				case e = <-settled:
					if e != nil {
						t.Fatal(e)
					}
				case <-time.After(time.Second):
					t.Fatal("terminal close before acknowledgment")
				}
			}
			retired, e := l.Execute(context.Background(), "original146", "SELECT 1")
			if e == nil || retired.NativeJSON != "" {
				t.Fatal("old lease replayed")
			}
			if mode == "loss" || mode == "cancel" {
				replacement, e = l.Replace()
				if e != nil {
					t.Fatal(e)
				}
			}
			if replacement != nil {
				defer replacement.Release()
				if e = replacement.Preconnect(context.Background()); e != nil {
					t.Fatal(e)
				}
				_, e = replacement.Execute(context.Background(), "original146", "SELECT 1")
				if e != nil {
					t.Fatal(e)
				}
			}
			evidence(t, "native147-"+mode, map[string]any{"original": original.Out, "original_acknowledged": true, "old_lease_revoked": true, "replacement_explicit": true})
		})
	}
}
func TestInfluxDB3NativeSessionCapturedTLSForLaterLeases(t *testing.T) {
	cfg, secret := nativeConfig(t, "tls")
	raw, e := os.ReadFile(cfg.CAFile)
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(t.TempDir(), "captured.pem")
	if e = os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	cfg.CAFile = path
	s, e := OpenScopedSession(context.Background(), 147, cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if e = os.WriteFile(path, []byte("replaced"), 0600); e != nil {
		t.Fatal(e)
	}
	l, e := s.ReserveQuery(4)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Release()
	out, e := l.Execute(context.Background(), "original146", "SELECT 1")
	if e != nil {
		t.Fatal("later lease reread certificate", e)
	}
	fresh, e := OpenScopedSession(context.Background(), 148, cfg, secret)
	if fresh != nil || !errors.Is(e, ErrTLS) {
		t.Fatal("fresh session ignored changed CA", e)
	}
	evidence(t, "native147-tls", map[string]any{"result": out, "original_tls_captured": true, "fresh_changed_ca_rejected": true})
}
