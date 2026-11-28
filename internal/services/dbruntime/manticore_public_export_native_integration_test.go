package dbruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
)

func TestManticoreNativePublicExportSourceAndSchemaChanges(t *testing.T) {
	f := manticorefixture.Read(t)
	ctx := context.Background()
	m := New()
	RegisterBuiltins(m, nil)
	defer m.Close()
	p := f.Profile(t, 9701)
	native, e := m.ConnectSession(ctx, p, f.Secret())
	if e != nil {
		t.Fatal(e)
	}
	q, e := native.(contract.QueryProvider).ReserveQuery(9701)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Release()
	run := func(sql string) {
		t.Helper()
		if _, e := q.Execute(ctx, "Manticore", sql); e != nil {
			t.Fatal(sql, e)
		}
	}
	var evidence []map[string]any
	for _, spec := range []struct {
		kind string
		rows int
	}{{"topology", 1001}, {"schema", 1001}, {"topology", 7}, {"schema", 7}, {"partial", 7}, {"sink", 7}} {
		t.Run(fmt.Sprintf("%s-%d", spec.kind, spec.rows), func(t *testing.T) {
			name := fmt.Sprintf("nyadb_export97_%d", time.Now().UnixNano())
			table := name + "_dist"
			other := name + "_other"
			run("CREATE TABLE " + name + " (title text,qty integer)")
			defer run("DROP TABLE " + name)
			run("CREATE TABLE " + other + " (title text,qty integer)")
			defer run("DROP TABLE " + other)
			for start := 1; start <= spec.rows; start += 200 {
				var rows []string
				for id := start; id < start+200 && id <= spec.rows; id++ {
					rows = append(rows, fmt.Sprintf("(%d,'original',7)", id))
				}
				run("INSERT INTO " + name + " (id,title,qty) VALUES " + strings.Join(rows, ","))
			}
			options := "local='" + name + "'"
			if spec.kind == "partial" {
				options += " agent='127.0.0.1:9:absent' agent_connect_timeout='100' agent_query_timeout='100'"
			}
			run("CREATE TABLE " + table + " type='distributed' " + options)
			defer run("DROP TABLE " + table)
			object := m.Namespace(p.ID, "Manticore").Object("table", table)
			lease, e := contract.ComposeData(native).ReserveDocument(object)
			if e != nil {
				t.Fatal(e)
			}
			defer lease.Close()
			emitted := 0
			err := lease.Runtime().Exporter(ctx, p.ID, "Manticore", table, contract.DataOptions{}, nil, func([]contract.DataValue) error {
				emitted++
				if emitted == 1 {
					switch spec.kind {
					case "topology":
						run("DROP TABLE " + table)
						run("CREATE TABLE " + table + " type='distributed' local='" + name + "' local='" + other + "'")
					case "schema":
						run("ALTER TABLE " + name + " ADD COLUMN changed integer")
					case "sink":
						f, e := os.OpenFile("/dev/full", os.O_WRONLY, 0)
						if e != nil {
							return e
						}
						defer f.Close()
						_, e = f.Write([]byte("original"))
						return e
					}
				}
				return nil
			})
			var failure *contract.DataExportError
			if !errors.As(err, &failure) || failure.Object != object || !json.Valid([]byte(failure.NativeJSON)) {
				t.Fatal("original export failure missing", err)
			}
			var receipt struct {
				Complete               bool
				RowsEmitted            int64
				CompletedBatches       int64
				Phase, Reason, Warning string
				Probe, LastProbe       json.RawMessage
				Batch                  struct {
					NativeJSON   json.RawMessage
					ReturnedRows int
					Offset       int64
				}
			}
			if e = json.Unmarshal([]byte(failure.NativeJSON), &receipt); e != nil {
				t.Fatal(e)
			}
			want := min(spec.rows, 1000)
			switch spec.kind {
			case "topology", "schema":
				if !errors.Is(err, contract.ErrDataExportChanged) || emitted != want || receipt.RowsEmitted != int64(want) || receipt.CompletedBatches != 0 {
					t.Fatal("changed final batch completed", emitted, receipt, err)
				}
				if spec.kind == "topology" && failure.Reason != "source_changed" || spec.kind == "schema" && failure.Reason != "schema_changed" {
					t.Fatal(failure.Reason)
				}
			case "partial":
				if !errors.Is(err, contract.ErrDataExportIncomplete) || emitted != 0 || receipt.Warning == "" || receipt.Phase != "probe" {
					t.Fatal(receipt, err)
				}
			case "sink":
				if failure.Reason != "sink_failed" || emitted != 1 || receipt.RowsEmitted != 0 {
					t.Fatal(receipt, err)
				}
			}
			if receipt.Complete {
				t.Fatal("failed export marked complete")
			}
			original := failure.NativeJSON
			if spec.kind == "partial" {
				run("DROP TABLE " + table)
				run("CREATE TABLE " + table + " type='distributed' local='" + name + "'")
			}
			actual := 0
			if e = lease.Runtime().Exporter(ctx, p.ID, "Manticore", table, contract.DataOptions{}, nil, func([]contract.DataValue) error { actual++; return nil }); e != nil || actual != spec.rows || failure.NativeJSON != original {
				t.Fatal("explicit new export repaired old receipt", actual, e)
			}
			evidence = append(evidence, map[string]any{"case": fmt.Sprintf("%s-%d", spec.kind, spec.rows), "receipt": json.RawMessage(original), "recovered_rows": actual, "error": err.Error()})
		})
	}
	f.Evidence(t, "public-export-changes.json", evidence)
}

func TestManticoreNativePublicExportLossAndOriginalRecovery(t *testing.T) {
	f := manticorefixture.Read(t)
	ctx := context.Background()
	var evidence []map[string]any
	for _, failure := range []string{"drop", "cancel", "replacement"} {
		t.Run(failure, func(t *testing.T) {
			m := New()
			RegisterBuiltins(m, nil)
			defer m.Close()
			p := f.Profile(t, 9711)
			control, e := m.ConnectSession(ctx, f.Profile(t, 9712), f.Secret())
			if e != nil {
				t.Fatal(e)
			}
			q, e := control.(contract.QueryProvider).ReserveQuery(9712)
			if e != nil {
				t.Fatal(e)
			}
			defer q.Release()
			run := func(sql string) {
				t.Helper()
				if _, e := q.Execute(ctx, "Manticore", sql); e != nil {
					t.Fatal(e)
				}
			}
			name := fmt.Sprintf("nyadb_export_loss97_%d", time.Now().UnixNano())
			table := name + "_dist"
			run("CREATE TABLE " + name + " (title text,qty integer)")
			defer run("DROP TABLE " + name)
			for start := 1; start <= 1001; start += 200 {
				var rows []string
				for id := start; id < start+200 && id <= 1001; id++ {
					rows = append(rows, fmt.Sprintf("(%d,'original',7)", id))
				}
				run("INSERT INTO " + name + " (id,title,qty) VALUES " + strings.Join(rows, ","))
			}
			run("CREATE TABLE " + table + " type='distributed' local='" + name + "'")
			defer run("DROP TABLE " + table)
			gate := manticorefixture.NewPacketGate(t, f.Endpoint)
			native, e := m.ConnectSession(ctx, manticorePublicGateProfile(t, p, gate), f.Secret())
			if e != nil {
				t.Fatal(e)
			}
			object := m.Namespace(p.ID, "Manticore").Object("table", table)
			lease, e := contract.ComposeData(native).ReserveDocument(object)
			if e != nil {
				t.Fatal(e)
			}
			defer lease.Close()
			mode := "hold"
			if failure == "drop" {
				mode = "drop"
			}
			observed := gate.Arm("SELECT * FROM `Manticore`.`"+table+"` ORDER BY `id` ASC LIMIT 1000,1000 OPTION max_matches=2000", mode)
			child, cancel := context.WithCancel(ctx)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- lease.Runtime().Exporter(child, p.ID, "Manticore", table, contract.DataOptions{}, nil, func([]contract.DataValue) error { return nil })
			}()
			manticorePublicObserved(t, observed)
			var replacement contract.Session
			if failure == "cancel" {
				cancel()
			} else if failure == "replacement" {
				replacement, e = m.ConnectSession(ctx, p, f.Secret())
				if e != nil {
					t.Fatal(e)
				}
			}
			var err error
			select {
			case err = <-done:
			case <-time.After(15 * time.Second):
				t.Fatal("original exporter did not acknowledge loss")
			}
			var original *contract.DataExportError
			if !errors.As(err, &original) || original.Object != object || gate.Calls() != 1 {
				t.Fatal(err)
			}
			var receipt struct {
				Complete                      bool
				RowsEmitted, CompletedBatches int64
				Reason                        string
				Batch                         struct {
					Offset     int64
					NativeJSON json.RawMessage
				}
			}
			if json.Unmarshal([]byte(original.NativeJSON), &receipt) != nil || receipt.Complete || receipt.RowsEmitted != 1000 || receipt.CompletedBatches != 1 || receipt.Batch.Offset != 1000 {
				t.Fatal(receipt, err)
			}
			before := original.NativeJSON
			gate.Resume()
			if replacement == nil {
				replacement, e = m.ConnectSession(ctx, p, f.Secret())
				if e != nil {
					t.Fatal(e)
				}
			}
			fresh, e := contract.ComposeData(replacement).ReserveDocument(object)
			if e != nil {
				t.Fatal(e)
			}
			defer fresh.Close()
			rows := 0
			if e = fresh.Runtime().Exporter(ctx, p.ID, "Manticore", table, contract.DataOptions{}, nil, func([]contract.DataValue) error { rows++; return nil }); e != nil || rows != 1001 || original.NativeJSON != before || gate.Calls() != 1 {
				t.Fatal(rows, e)
			}
			lease.Close()
			native.Close()
			if !m.IsConnected(p.ID) || m.Generation(control.ProfileID()) != control.Generation() {
				t.Fatal("old close retired replacement/sibling")
			}
			evidence = append(evidence, map[string]any{"case": failure, "receipt": json.RawMessage(before), "generation": native.Generation(), "replacement_generation": replacement.Generation(), "recovered_rows": rows, "original_dispatches": gate.Calls()})
		})
	}
	f.Evidence(t, "public-export-loss.json", evidence)
}
