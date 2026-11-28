package dbruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
)

func TestManticoreNativePublicRemoteExportStopRestart(t *testing.T) {
	f := manticorefixture.ReadLifecycle(t)
	ctx := context.Background()
	m := New()
	RegisterBuiltins(m, nil)
	defer m.Close()
	native, e := m.ConnectSession(ctx, f.Profile(t, 9801), f.Secret())
	if e != nil {
		t.Fatal(e)
	}
	q, e := native.(contract.QueryProvider).ReserveQuery(9801)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Release()
	openRemote := func() contract.QueryLease {
		t.Helper()
		s, e := m.ConnectSession(ctx, f.Remote().Profile(t, 9802), f.Secret())
		if e != nil {
			t.Fatal(e)
		}
		q, e := s.(contract.QueryProvider).ReserveQuery(9802)
		if e != nil {
			t.Fatal(e)
		}
		return q
	}
	remote := openRemote()
	defer remote.Release()
	run := func(q contract.QueryLease, sql string) contract.SQLResult {
		t.Helper()
		r, e := q.Execute(ctx, "Manticore", sql)
		if e != nil {
			t.Fatal(sql, e)
		}
		return r
	}
	name := fmt.Sprintf("nyadb_remote98_%d", time.Now().UnixNano())
	a, b := name+"_a", name+"_b"
	run(q, "CREATE TABLE "+a+" (title text,qty integer)")
	run(remote, "CREATE TABLE "+b+" (title text,qty integer)")
	for start := 1; start <= 1001; start += 200 {
		var rows []string
		for id := start; id < start+200 && id <= 1001; id++ {
			rows = append(rows, fmt.Sprintf("(%d,'local',7)", id))
		}
		run(q, "INSERT INTO "+a+" (id,title,qty) VALUES "+strings.Join(rows, ","))
	}
	run(remote, "INSERT INTO "+b+" (id,title,qty) VALUES (1002,'remote 猫',8),(1003,'remote two',9)")
	var evidence []map[string]any
	for _, kind := range []string{"mixed-before", "mixed-during", "remote-before", "remote-during"} {
		t.Run(kind, func(t *testing.T) {
			table := name + "_" + strings.ReplaceAll(kind, "-", "_")
			options := "agent='" + f.Agent() + ":" + b + "' agent_connect_timeout='100' agent_query_timeout='100'"
			mixed := strings.HasPrefix(kind, "mixed")
			want := 2
			stopAt := 1
			if mixed {
				options = "local='" + a + "' " + options
				want = 1003
				stopAt = 1000
			}
			run(q, "CREATE TABLE "+table+" type='distributed' "+options)
			object := m.Namespace(native.ProfileID(), "Manticore").Object("table", table)
			lease, e := contract.ComposeData(native).ReserveDocument(object)
			if e != nil {
				t.Fatal(e)
			}
			defer lease.Close()
			export := func(sink func([]contract.DataValue) error) error {
				return lease.Runtime().Exporter(ctx, native.ProfileID(), "Manticore", table, contract.DataOptions{}, nil, sink)
			}
			originalRows := 0
			if e = export(func([]contract.DataValue) error { originalRows++; return nil }); e != nil || originalRows != want {
				t.Fatal("healthy export", originalRows, e)
			}
			before := strings.HasSuffix(kind, "before")
			if before {
				if _, e = f.RemoteAction(ctx, "stop"); e != nil {
					t.Fatal(e)
				}
			}
			emitted := 0
			err := export(func([]contract.DataValue) error {
				emitted++
				if !before && emitted == stopAt {
					_, e := f.RemoteAction(ctx, "stop")
					return e
				}
				return nil
			})
			// Always bring back the captured remote before making assertions/readback.
			endpoint, restartErr := f.RemoteAction(ctx, "start")
			if restartErr != nil {
				t.Fatal(restartErr)
			}
			if endpoint != f.Remote().Endpoint {
				t.Fatal("runner changed fixed published endpoint")
			}
			var failure *contract.DataExportError
			if !errors.As(err, &failure) || failure.Object != object {
				t.Fatal("failed original export receipt absent", err)
			}
			var receipt struct {
				Complete                      bool
				RowsEmitted, CompletedBatches int64
				Reason, Phase                 string
			}
			if json.Unmarshal([]byte(failure.NativeJSON), &receipt) != nil || receipt.Complete || receipt.CompletedBatches != 0 {
				t.Fatal(failure.NativeJSON)
			}
			expected := stopAt
			if before {
				expected = 0
			}
			if !before && !mixed {
				expected = 2
			}
			if emitted != expected || receipt.RowsEmitted != int64(expected) {
				t.Fatal("wrong acknowledged sink rows", emitted, receipt)
			}
			original := failure.NativeJSON
			fresh := openRemote()
			readback := run(fresh, "SELECT * FROM "+b+" ORDER BY id ASC")
			fresh.Release()
			if len(readback.Sets) != 1 || len(readback.Sets[0].Rows) != 2 {
				t.Fatal("original remote data lost", readback)
			}
			recovered := 0
			if e = export(func([]contract.DataValue) error { recovered++; return nil }); e != nil || recovered != want || failure.NativeJSON != original {
				t.Fatal("explicit recovery changed original failure", recovered, e)
			}
			if native.Generation() != m.Generation(native.ProfileID()) {
				t.Fatal("agent restart replaced coordinator session")
			}
			evidence = append(evidence, map[string]any{"case": kind, "original_failure": json.RawMessage(original), "recovered_rows": recovered, "remote_readback": readback, "generation": native.Generation(), "original_generation_retained": true})
		})
	}
	f.Evidence(t, "public-remote-export.json", evidence)
}

func TestManticoreNativePublicRemoteShapeBetweenProbeAndRead(t *testing.T) {
	f := manticorefixture.ReadLifecycle(t)
	ctx := context.Background()
	m := New()
	RegisterBuiltins(m, nil)
	defer m.Close()
	remote, e := m.ConnectSession(ctx, f.Remote().Profile(t, 9812), f.Secret())
	if e != nil {
		t.Fatal(e)
	}
	q, e := remote.(contract.QueryProvider).ReserveQuery(9812)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Release()
	run := func(q contract.QueryLease, sql string) {
		t.Helper()
		if _, e := q.Execute(ctx, "Manticore", sql); e != nil {
			t.Fatal(sql, e)
		}
	}
	source := fmt.Sprintf("nyadb_shape98_%d", time.Now().UnixNano())
	table := source + "_dist"
	run(q, "CREATE TABLE "+source+" (title text,qty integer)")
	run(q, "INSERT INTO "+source+" (id,title,qty) VALUES (1,'remote',7)")
	control, e := m.ConnectSession(ctx, f.Profile(t, 9813), f.Secret())
	if e != nil {
		t.Fatal(e)
	}
	c, e := control.(contract.QueryProvider).ReserveQuery(9813)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Release()
	run(c, "CREATE TABLE "+table+" type='distributed' agent='"+f.Agent()+":"+source+"'")
	gate := manticorefixture.NewPacketGate(t, f.Endpoint)
	native, e := m.ConnectSession(ctx, manticorePublicGateProfile(t, f.Profile(t, 9811), gate), f.Secret())
	if e != nil {
		t.Fatal(e)
	}
	object := m.Namespace(9811, "Manticore").Object("table", table)
	lease, e := contract.ComposeData(native).ReserveDocument(object)
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Close()
	observed := gate.Arm("SELECT * FROM `Manticore`.`"+table+"` LIMIT 0", "hold")
	done := make(chan error, 1)
	rows := 0
	go func() {
		done <- lease.Runtime().Exporter(ctx, 9811, "Manticore", table, contract.DataOptions{}, nil, func([]contract.DataValue) error { rows++; return nil })
	}()
	manticorePublicObserved(t, observed)
	run(q, "ALTER TABLE "+source+" ADD COLUMN added integer")
	gate.Resume()
	var err error
	select {
	case err = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("changed shape exporter did not settle")
	}
	var failure *contract.DataExportError
	if !errors.As(err, &failure) || !errors.Is(err, contract.ErrDataExportChanged) || failure.Reason != "schema_changed" {
		t.Fatal("probe/read schema change accepted", err)
	}
	original := failure.NativeJSON
	freshRows := 0
	if e = lease.Runtime().Exporter(ctx, 9811, "Manticore", table, contract.DataOptions{}, nil, func([]contract.DataValue) error { freshRows++; return nil }); e != nil || freshRows != 1 || failure.NativeJSON != original {
		t.Fatal(freshRows, e)
	}
	run(q, "DELETE FROM "+source+" WHERE id=1")
	emptyRows := 0
	if e = lease.Runtime().Exporter(ctx, 9811, "Manticore", table, contract.DataOptions{}, nil, func([]contract.DataValue) error { emptyRows++; return nil }); e != nil || emptyRows != 0 {
		t.Fatal("healthy empty source", emptyRows, e)
	}
	f.Evidence(t, "public-remote-shape.json", map[string]any{"original_failure": json.RawMessage(original), "rows_before_error": rows, "explicit_recovered_rows": freshRows, "healthy_empty_rows": emptyRows})
}
