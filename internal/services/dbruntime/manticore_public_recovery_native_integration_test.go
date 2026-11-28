package dbruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
)

func manticorePublicGateProfile(t *testing.T, p connections.Profile, gate *manticorefixture.PacketGate) connections.Profile {
	t.Helper()
	host, port, err := net.SplitHostPort(gate.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		t.Fatal(err)
	}
	p.Host, p.Port = host, uint16(n)
	return p
}

func manticorePublicObserved(t *testing.T, observed <-chan []byte) []byte {
	t.Helper()
	select {
	case packet := <-observed:
		return packet
	case <-time.After(15 * time.Second):
		t.Fatal("original native response did not reach gate")
	}
	return nil
}

func TestManticoreNativePublicCanceledAndSupersededOpens(t *testing.T) {
	f := manticorefixture.Read(t)
	ctx := context.Background()
	m := New()
	RegisterBuiltins(m, nil)
	defer m.Close()
	p := f.Profile(t, 9203)
	siblingProfile := f.Profile(t, 9204)
	sibling, err := m.ConnectSession(ctx, siblingProfile, f.Secret())
	if err != nil {
		t.Fatal(err)
	}
	gate := manticorefixture.NewPacketGate(t, f.Endpoint)
	proxied := manticorePublicGateProfile(t, p, gate)
	type response struct {
		session contract.Session
		err     error
	}
	for _, mode := range []string{"cancel", "replacement"} {
		t.Run(mode, func(t *testing.T) {
			observed := gate.Arm("SHOW DATABASES", "hold")
			child, cancel := context.WithCancel(ctx)
			defer cancel()
			done := make(chan response, 1)
			go func() { s, err := m.ConnectSession(child, proxied, f.Secret()); done <- response{s, err} }()
			manticorePublicObserved(t, observed)
			var replacement contract.Session
			if mode == "cancel" {
				cancel()
			} else {
				replacement, err = m.ConnectSession(ctx, p, f.Secret())
				if err != nil {
					t.Fatal(err)
				}
			}
			select {
			case old := <-done:
				if old.session != nil || old.err == nil {
					t.Fatal("late open published original session")
				}
			case <-time.After(15 * time.Second):
				t.Fatal("canceled open did not acknowledge")
			}
			gate.Resume()
			if mode == "cancel" && m.IsConnected(p.ID) {
				t.Fatal("canceled public session remained published")
			}
			if replacement != nil && (!m.IsConnected(p.ID) || m.Generation(p.ID) != replacement.Generation()) {
				t.Fatal("late original close revoked replacement")
			}
			if !m.IsConnected(siblingProfile.ID) || m.Generation(siblingProfile.ID) != sibling.Generation() {
				t.Fatal("foreign profile changed")
			}
		})
	}
	f.Evidence(t, "public-canceled-opens.json", map[string]any{"original_probes": gate.Calls(), "canceled_never_published": true, "replacement_alive": m.IsConnected(p.ID), "sibling_generation": sibling.Generation()})
}

func TestManticoreNativePublicOriginalLossReceiptsAndNoReplay(t *testing.T) {
	f := manticorefixture.Read(t)
	ctx := context.Background()
	m := New()
	RegisterBuiltins(m, nil)
	defer m.Close()
	p := f.Profile(t, 9205)
	control, err := m.ConnectSession(ctx, f.Profile(t, 9206), f.Secret())
	if err != nil {
		t.Fatal(err)
	}
	q, err := control.(contract.QueryProvider).ReserveQuery(9205)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	run := func(sql string) contract.SQLResult {
		t.Helper()
		r, e := q.Execute(ctx, "Manticore", sql)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	table := fmt.Sprintf("nyadb_public_loss92_%d", time.Now().UnixNano())
	run("CREATE TABLE " + table + " (title text, qty integer)")
	defer run("DROP TABLE " + table)
	gate := manticorefixture.NewPacketGate(t, f.Endpoint)
	proxied := manticorePublicGateProfile(t, p, gate)
	session, err := m.ConnectSession(ctx, proxied, f.Secret())
	if err != nil {
		t.Fatal(err)
	}
	query, err := session.(contract.QueryProvider).ReserveQuery(9206)
	if err != nil {
		t.Fatal(err)
	}
	defer query.Release()
	source := "INSERT INTO " + table + " (id,title,qty) VALUES (1,'sql original',7)"
	observed := gate.Arm(source, "drop")
	lostSQL, err := query.Execute(ctx, "Manticore", source)
	if err == nil || !errors.Is(err, contract.ErrSQLSessionLost) {
		t.Fatal("SQL loss not retained", err)
	}
	packet := manticorePublicObserved(t, observed)
	if len(packet) < 5 || packet[4] != 0 {
		t.Fatal("actual server OK was not captured")
	}
	var sqlReceipt struct {
		Statements []struct {
			SQL, State               string
			Dispatched, Acknowledged bool
		}
	}
	if err = json.Unmarshal([]byte(lostSQL.NativeJSON), &sqlReceipt); err != nil || len(sqlReceipt.Statements) != 1 || !sqlReceipt.Statements[0].Dispatched || sqlReceipt.Statements[0].Acknowledged || sqlReceipt.Statements[0].State != "uncertain" {
		t.Fatal("original SQL receipt changed", err, lostSQL.NativeJSON)
	}
	gate.Resume()
	if _, err = query.Execute(ctx, "Manticore", source); err == nil || gate.Calls() != 1 {
		t.Fatal("lost physical owner replayed SQL")
	}
	if len(run("SELECT id FROM "+table+" WHERE id=1").Rows) != 1 {
		t.Fatal("withheld OK did not belong to actual write")
	}
	object := contract.ObjectRef{ProfileID: p.ID, Catalog: "Manticore", Kind: "table", Name: table}
	results := map[string]any{"sql": lostSQL}
	for index, mode := range []string{"drop", "cancel"} {
		d, err := contract.ComposeData(session).ReserveDocument(object)
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		r := d.Runtime()
		id := strconv.Itoa(2 + index)
		edit := contract.DataEdit{Kind: "insert", Values: map[string]contract.DataValue{"id": {Kind: contract.Integer, Text: id}, "title": {Kind: contract.Text, Text: "original " + mode}}}
		plan, err := r.PreviewEdits(ctx, p.ID, "Manticore", table, []contract.DataEdit{edit})
		if err != nil {
			t.Fatal(err)
		}
		defer plan.Close()
		var request struct{ Statements []struct{ SQL string } }
		if err = json.Unmarshal([]byte(plan.Snapshot().NativeJSON), &request); err != nil || len(request.Statements) != 1 {
			t.Fatal("native plan statements missing", err)
		}
		observed = gate.Arm(request.Statements[0].SQL, mode)
		child, cancel := context.WithCancel(ctx)
		type response struct {
			result *contract.DataEditResult
			err    error
		}
		done := make(chan response, 1)
		go func() { out, e := r.SubmitEdits(child, p.ID, "Manticore", table, plan); done <- response{out, e} }()
		packet = manticorePublicObserved(t, observed)
		if len(packet) < 5 || packet[4] != 0 {
			t.Fatal("original data OK absent")
		}
		if mode == "cancel" {
			cancel()
		}
		var out response
		select {
		case out = <-done:
		case <-time.After(15 * time.Second):
			t.Fatal("original data cancellation did not settle")
		}
		cancel()
		if out.result == nil || !errors.Is(out.err, contract.ErrDataCommitUncertain) || out.result.Sequential == nil || out.result.Sequential.Statements[0].State != contract.DataWriteUnknown || out.result.CommitConfirmed {
			t.Fatal("unknown original receipt changed", out.err, out.result)
		}
		gate.Resume()
		if len(run("SELECT id FROM "+table+" WHERE id="+id).Rows) != 1 {
			t.Fatal("withheld response was not an actual data write")
		}
		if _, err = r.Count(ctx, p.ID, "Manticore", table); err != nil {
			t.Fatal(err)
		}
		if _, err = r.PreviewEdits(ctx, p.ID, "Manticore", table, []contract.DataEdit{edit}); !errors.Is(err, contract.ErrDataCommitUncertain) {
			t.Fatal("later read unblocked original unknown write", err)
		}
		if _, err = r.SubmitEdits(ctx, p.ID, "Manticore", table, plan); err == nil {
			t.Fatal("unknown original plan replayed")
		}
		results[mode] = out.result
	}
	replacement, err := m.ConnectSession(ctx, p, f.Secret())
	if err != nil || replacement.Generation() <= session.Generation() {
		t.Fatal(err)
	}
	if _, err = query.Execute(ctx, "Manticore", source); err == nil {
		t.Fatal("reconnect rebound old physical owner")
	}
	if len(run("SELECT id FROM "+table).Rows) != 3 || gate.Calls() != 3 {
		t.Fatal("recovery changed native write count")
	}
	results["original_generation"], results["replacement_generation"], results["native_dispatched_writes"] = session.Generation(), replacement.Generation(), gate.Calls()
	f.Evidence(t, "public-original-loss.json", results)
}
