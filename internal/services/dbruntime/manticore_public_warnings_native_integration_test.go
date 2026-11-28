package dbruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
)

func TestManticoreNativePublicOriginalWarningsAndCleanStatements(t *testing.T) {
	f := manticorefixture.Read(t)
	ctx := context.Background()
	m := New()
	RegisterBuiltins(m, nil)
	defer m.Close()
	p := f.Profile(t, 9501)
	s, err := m.ConnectSession(ctx, p, f.Secret())
	if err != nil {
		t.Fatal(err)
	}
	q, err := s.(contract.QueryProvider).ReserveQuery(9501)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	run := func(sql string) contract.SQLResult {
		t.Helper()
		out, e := q.Execute(ctx, "Manticore", sql)
		if e != nil {
			t.Fatal(sql, e)
		}
		return out
	}
	name := fmt.Sprintf("nyadb_warnings95_%d", time.Now().UnixNano())
	distributed := name + "_distributed"
	run("CREATE TABLE " + name + " (title text,qty integer)")
	defer run("DROP TABLE " + name)
	run("INSERT INTO " + name + " (id,title,qty) VALUES (1,'original',7)")
	run("CREATE TABLE " + distributed + " type='distributed' local='" + name + "' agent='127.0.0.1:9:absent' agent_connect_timeout='100' agent_query_timeout='100'")
	defer run("DROP TABLE " + distributed)
	partial := run("SELECT * FROM " + distributed)
	if len(partial.Rows) != 1 || partial.Rows[0][0] != "1" || partial.Steps[0].State != "completed" || !strings.Contains(partial.Steps[0].Warning, "127.0.0.1:9") {
		t.Fatal("original partial SQL lacks warnings", partial)
	}
	type nativeStatement struct {
		SQL, State   string
		Acknowledged bool
		WarningCount *uint16
		Warnings     *contract.NativeMetadataObservation
		WarningError string
	}
	var original struct{ Statements []nativeStatement }
	if err = json.Unmarshal([]byte(partial.NativeJSON), &original); err != nil || len(original.Statements) != 1 {
		t.Fatal(err)
	}
	first := original.Statements[0]
	if !first.Acknowledged || first.WarningCount == nil || *first.WarningCount != 1 || first.Warnings == nil || first.Warnings.Command != "SHOW WARNINGS" || len(first.Warnings.Result.Rows) != 1 || first.WarningError != "" {
		t.Fatal("complete original diagnostic", first)
	}
	if code := first.Warnings.Result.Rows[0][1].Text; code != "1000" {
		t.Fatal(code)
	}
	// Constant SELECT preserves previous session warning rows server-side. Its
	// own terminal count is zero and must not inherit the previous diagnostic.
	clean := run("SELECT 123")
	if clean.Steps[0].Warning != "" {
		t.Fatal("stale warning attributed to clean statement", clean)
	}
	stale := run("SHOW WARNINGS")
	if len(stale.Rows) != 1 || !strings.Contains(stale.Rows[0][2], "127.0.0.1:9") || stale.Steps[0].Warning != "" {
		t.Fatal("native session diagnostic semantics changed", stale)
	}
	source := "SELECT COUNT(*) FROM " + distributed + ";SELECT 123;UPDATE " + name + " SET qty=8 WHERE id=1;SELECT * FROM " + name
	script := run(source)
	if len(script.Steps) != 4 || len(script.Sets) != 4 || script.AffectedRows != 1 || script.Steps[0].Warning == "" {
		t.Fatal("original multistatement diagnostics", script)
	}
	for i, step := range script.Steps {
		if step.State != "completed" || i > 0 && step.Warning != "" {
			t.Fatal(i, step)
		}
	}
	if err = json.Unmarshal([]byte(script.NativeJSON), &original); err != nil {
		t.Fatal(err)
	}
	for i, step := range original.Statements {
		if step.WarningCount == nil || *step.WarningCount != uint16(map[bool]int{true: 1, false: 0}[i == 0]) || i > 0 && step.Warnings != nil {
			t.Fatal("original per-statement warning attribution", i, step)
		}
	}
	meta := run("SELECT * FROM " + distributed + ";SHOW META")
	if meta.Steps[0].Warning == "" || meta.Steps[1].Warning != "" || len(meta.Sets) != 2 || meta.Sets[1].Rows[0][0].Text != "warning" {
		t.Fatal("automatic diagnostic read changed SHOW META", meta)
	}
	streamRows := 0
	streamed, err := q.ExecuteStream(ctx, "Manticore", "SELECT * FROM "+distributed, func(index int, cols []contract.Column, row []contract.Cell) error { streamRows++; return nil })
	if err != nil || streamRows != 1 || streamed.Steps[0].Warning == "" {
		t.Fatal("stream original warnings", streamRows, streamed, err)
	}
	if !reflect.DeepEqual(partial.Steps[0].Warning, "warning [1000]: "+first.Warnings.Result.Rows[0][2].Text) {
		t.Fatal("later read changed original warning")
	}
	f.Evidence(t, "public-original-warnings.json", map[string]any{"partial": partial, "clean": clean, "stale_native_warnings": stale, "script": script, "metadata": meta, "streamed": streamed, "stream_rows": streamRows})
}

func TestManticoreNativePublicWarningObservationLossDoesNotChangeAcknowledgement(t *testing.T) {
	f := manticorefixture.Read(t)
	var evidence []map[string]any
	for _, failure := range []string{"drop", "cancel", "replacement"} {
		t.Run(failure, func(t *testing.T) {
			ctx := context.Background()
			m := New()
			RegisterBuiltins(m, nil)
			defer m.Close()
			p := f.Profile(t, 9502)
			control, e := m.ConnectSession(ctx, f.Profile(t, 9503), f.Secret())
			if e != nil {
				t.Fatal(e)
			}
			q, e := control.(contract.QueryProvider).ReserveQuery(9502)
			if e != nil {
				t.Fatal(e)
			}
			defer q.Release()
			run := func(sql string) contract.SQLResult {
				t.Helper()
				out, e := q.Execute(ctx, "Manticore", sql)
				if e != nil {
					t.Fatal(e)
				}
				return out
			}
			name := fmt.Sprintf("nyadb_warning_loss95_%d", time.Now().UnixNano())
			distributed := name + "_distributed"
			run("CREATE TABLE " + name + " (title text,qty integer)")
			defer run("DROP TABLE " + name)
			run("INSERT INTO " + name + " (id,title,qty) VALUES (1,'original',7)")
			run("CREATE TABLE " + distributed + " type='distributed' local='" + name + "' agent='127.0.0.1:9:absent' agent_connect_timeout='100' agent_query_timeout='100'")
			defer run("DROP TABLE " + distributed)
			gate := manticorefixture.NewPacketGate(t, f.Endpoint)
			s, e := m.ConnectSession(ctx, manticorePublicGateProfile(t, p, gate), f.Secret())
			if e != nil {
				t.Fatal(e)
			}
			lease, e := s.(contract.QueryProvider).ReserveQuery(9503)
			if e != nil {
				t.Fatal(e)
			}
			defer lease.Release()
			mode := "hold"
			if failure == "drop" {
				mode = "drop"
			}
			observed := gate.Arm("SHOW WARNINGS", mode)
			child, cancel := context.WithCancel(ctx)
			defer cancel()
			source := "SELECT * FROM " + distributed + ";INSERT INTO " + name + " (id,qty) VALUES (999,99)"
			type response struct {
				result contract.SQLResult
				err    error
			}
			done := make(chan response, 1)
			go func() { out, e := lease.Execute(child, "Manticore", source); done <- response{out, e} }()
			packet := manticorePublicObserved(t, observed)
			if len(packet) < 5 || packet[4] != 3 {
				t.Fatal("original SHOW WARNINGS columns were not captured", packet)
			}
			var replacement contract.Session
			if failure == "cancel" {
				cancel()
			} else if failure == "replacement" {
				replacement, e = m.ConnectSession(ctx, p, f.Secret())
				if e != nil {
					t.Fatal(e)
				}
			}
			var out response
			select {
			case out = <-done:
			case <-time.After(15 * time.Second):
				t.Fatal("original diagnostic executor did not settle")
			}
			if out.err == nil || !errors.Is(out.err, contract.ErrSQLSessionLost) || len(out.result.Steps) != 2 || out.result.Steps[0].State != "completed" || out.result.Steps[0].Warning == "" || out.result.Steps[1].State != "not_executed" || len(out.result.Rows) != 1 || gate.Calls() != 1 {
				t.Fatal("diagnostic loss rewrote acknowledged execution", out.result, out.err)
			}
			var receipt struct {
				Statements []struct {
					State        string
					Acknowledged bool
					WarningCount *uint16
					WarningError string
					Warnings     *contract.NativeMetadataObservation
				}
			}
			if e = json.Unmarshal([]byte(out.result.NativeJSON), &receipt); e != nil {
				t.Fatal(e)
			}
			first := receipt.Statements[0]
			if !first.Acknowledged || first.State != "completed" || first.WarningCount == nil || *first.WarningCount != 1 || first.WarningError == "" || first.Warnings == nil || first.Warnings.Error == "" {
				t.Fatal("original warning count/failure not preserved", first)
			}
			original := out.result.NativeJSON
			gate.Resume()
			if _, e = lease.Execute(ctx, "Manticore", source); e == nil {
				t.Fatal("original failed diagnostic owner replayed SQL")
			}
			if replacement == nil {
				replacement, e = m.ConnectSession(ctx, p, f.Secret())
				if e != nil {
					t.Fatal(e)
				}
			}
			fresh, e := replacement.(contract.QueryProvider).ReserveQuery(9504)
			if e != nil {
				t.Fatal(e)
			}
			defer fresh.Release()
			actual, e := fresh.Execute(ctx, "Manticore", "SELECT id FROM "+name+" WHERE id=999")
			if e != nil || len(actual.Rows) != 0 || out.result.NativeJSON != original || gate.Calls() != 1 || m.Generation(control.ProfileID()) != control.Generation() {
				t.Fatal("recovery replayed or repaired original", actual, e)
			}
			s.Close()
			if !m.IsConnected(p.ID) {
				t.Fatal("old close retired replacement")
			}
			evidence = append(evidence, map[string]any{"failure": failure, "original": out.result, "actual": actual, "diagnostic_dispatches": gate.Calls(), "generation": s.Generation(), "replacement_generation": replacement.Generation()})
		})
	}
	f.Evidence(t, "public-original-warning-loss.json", evidence)
}
