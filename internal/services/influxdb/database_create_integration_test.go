package influxdb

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

func nativeCreateLease(t *testing.T, s *Session, document, name string) contract.DatabaseCreateDocumentLease {
	t.Helper()
	l, err := s.ReserveDatabaseCreateDocument(contract.DatabaseCreateDocumentRequest{DocumentID: document, Target: contract.DatabaseCreateTarget{Namespace: s.Namespace(name), Generation: s.Generation()}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}
func nativeCreateSnapshot(t *testing.T, l contract.DatabaseCreateDocumentLease) contract.DatabaseCreateSnapshot {
	t.Helper()
	v, err := l.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func nativeCreateReceipt(t *testing.T, out contract.DatabaseCreateOutcome) Receipt {
	t.Helper()
	var r Receipt
	if out.Receipt == nil || json.Unmarshal([]byte(out.Receipt.NativeJSON), &r) != nil {
		t.Fatal("original receipt missing", out.Error)
	}
	return r
}

func TestNativeInfluxDatabaseCreateOriginalTargets(t *testing.T) {
	f := native(t)
	ctx := context.Background()
	for _, cfg := range append(f.Cases, f.FluxFault) {
		languages := []string{InfluxQL}
		if cfg.Config.Version == 2 {
			languages = append(languages, Flux)
		}
		for _, language := range languages {
			t.Run(cfg.Name+"-"+language, func(t *testing.T) {
				s, err := OpenScopedSession(ctx, 161, cfg.Config, cfg.Secret, language)
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				name := `create161_` + cfg.Name + "_" + language + `_%猫" database`
				l := nativeCreateLease(t, s, "create", name)
				before := nativeCreateSnapshot(t, l)
				if before.Exists || !before.NameOnly || before.NativeID != "" || before.DDL != "" {
					t.Fatal("fabricated native identity")
				}
				altered := before
				altered.CreateSQL += `; DROP DATABASE "original152"`
				if out := l.Create(ctx, altered); out.Receipt != nil || !errors.Is(out.Error, contract.ErrNamespaceChanged) {
					t.Fatal("changed SQL executed", out.Error)
				}
				existing := nativeCreateLease(t, s, "existing", cfg.Database)
				known := nativeCreateSnapshot(t, existing)
				if !known.Exists {
					t.Fatal("existing original database absent")
				}
				if out := existing.Create(ctx, known); out.Receipt != nil || out.Error == nil {
					t.Fatal("existing database recreated")
				}
				out := l.Create(ctx, before)
				r := nativeCreateReceipt(t, out)
				if !r.Submitted || !r.ResponseComplete {
					t.Fatal("native acknowledgement missing", out.Error)
				}
				actual := nativeCreateSnapshot(t, l)
				if cfg.Config.Version == 1 {
					if out.Error != nil || out.State != "committed" || !out.Verified || out.Actual == nil || !actual.Exists || !out.Actual.NameOnly || out.Actual.NativeID != "" || out.Actual.DDL != "" {
						t.Fatal("native create failed", out.Error)
					}
				} else if out.State != "not_executed" || out.Verified || out.Error == nil || actual.Exists || !strings.Contains(string(r.Body), "not implemented: CREATE DATABASE") {
					t.Fatal("V2 bucket creation was fabricated", out.Error)
				}
				retained := l.OriginalOutcome()
				if out := l.Create(ctx, before); out.Receipt != nil || !errors.Is(out.Error, contract.ErrDatabaseCreateConsumed) {
					t.Fatal("completed confirmation replayed", out.Error)
				}
				if !reflect.DeepEqual(retained, l.OriginalOutcome()) {
					t.Fatal("later read/replay changed original")
				}
				evidence(t, f.Evidence, "create161-"+cfg.Name+"-"+language, map[string]any{"name": name, "language": language, "before": before, "outcome": out, "later": actual, "original_retained": true})
			})
		}
	}
}

func TestNativeInfluxDatabaseCreateChangedObservationAndDenial(t *testing.T) {
	f := native(t)
	ctx := context.Background()
	s, err := OpenScopedSession(ctx, 161, f.Fault.Config, f.Fault.Secret, InfluxQL)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	l := nativeCreateLease(t, s, "changed", "create161_changed")
	before := nativeCreateSnapshot(t, l)
	c := openNative(t, f.Fault)
	_, r, err := c.InfluxQL(ctx, "", before.CreateSQL)
	if err != nil {
		t.Fatal(err)
	}
	out := l.Create(ctx, before)
	if out.Receipt != nil || !errors.Is(out.Error, contract.ErrNamespaceChanged) {
		t.Fatal("changed observation executed", out.Error)
	}
	// A confirmation sealed for one original profile/document cannot be used by another.
	other, err := OpenScopedSession(ctx, 162, f.Fault.Config, f.Fault.Secret, InfluxQL)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	foreign := nativeCreateLease(t, other, "changed", "create161_changed")
	if out := foreign.Create(ctx, before); out.Receipt != nil || out.Error == nil {
		t.Fatal("foreign profile accepted")
	}
	denied, err := OpenScopedSession(ctx, 163, f.CreateDenied.Config, f.CreateDenied.Secret, InfluxQL)
	if err != nil {
		t.Fatal(err)
	}
	defer denied.Close()
	dl := nativeCreateLease(t, denied, "denied", "create161_denied")
	v := nativeCreateSnapshot(t, dl)
	rejected := dl.Create(ctx, v)
	receipt := nativeCreateReceipt(t, rejected)
	if rejected.Error == nil || rejected.Verified || receipt.Status != 403 || rejected.State != "not_executed" {
		t.Fatal("native privilege rejection lost", receipt.Status, rejected.Error)
	}
	evidence(t, f.Evidence, "create161-changed-denied", map[string]any{"external_create": r, "changed_not_submitted": true, "foreign_profile_rejected": true, "denied": rejected})
}

func TestNativeInfluxDatabaseCreateLossCancellationAndClose(t *testing.T) {
	f := native(t)
	ctx := context.Background()
	for _, mode := range []string{"loss", "cancel", "close", "disconnect", "postloss"} {
		t.Run(mode, func(t *testing.T) {
			cfg := f.Fault
			if mode == "postloss" {
				cfg.Config.URLParams += "&create161=postloss"
			}
			s, err := OpenScopedSession(ctx, 161, cfg.Config, cfg.Secret, InfluxQL)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			l := nativeCreateLease(t, s, mode, "create161_fault_"+mode)
			before := nativeCreateSnapshot(t, l)
			call, cancel := context.WithCancel(ctx)
			defer cancel()
			ch := make(chan contract.DatabaseCreateOutcome, 1)
			go func() { ch <- l.Create(call, before) }()
			marker := "forward-create-" + mode + ".json"
			until := time.Now().Add(20 * time.Second)
			for {
				if _, err := os.Stat(filepath.Join(f.Evidence, marker)); err == nil {
					break
				}
				if time.Now().After(until) {
					t.Fatal("write did not reach original native server")
				}
				time.Sleep(5 * time.Millisecond)
			}
			switch mode {
			case "cancel":
				cancel()
			case "close":
				l.Close()
			case "disconnect":
				s.Close()
			}
			var out contract.DatabaseCreateOutcome
			select {
			case out = <-ch:
			case <-time.After(15 * time.Second):
				t.Fatal("original executor did not settle")
			}
			r := nativeCreateReceipt(t, out)
			if !r.Submitted || out.Verified || out.Error == nil {
				t.Fatal("lost acknowledgement accepted", out.Error)
			}
			if mode == "postloss" {
				if out.State != "committed" || !r.ResponseComplete {
					t.Fatal("original commit ack lost")
				}
			} else if out.State != "uncertain" || r.ResponseComplete {
				t.Fatal("write uncertainty lost")
			}
			var later *contract.DatabaseCreateSnapshot
			if mode != "close" && mode != "disconnect" {
				retained := l.OriginalOutcome()
				v := nativeCreateSnapshot(t, l)
				later = &v
				if !v.Exists {
					t.Fatal("native created database missing")
				}
				if blocked := l.Create(ctx, before); !errors.Is(blocked.Error, contract.ErrDatabaseCreateUnresolved) || blocked.Receipt != nil {
					t.Fatal("uncertain write replayed", blocked.Error)
				}
				if !reflect.DeepEqual(retained, l.OriginalOutcome()) {
					t.Fatal("read repaired original uncertainty")
				}
			} else if l.OriginalOutcome() != nil {
				t.Fatal("closed document retained cache")
			}
			evidence(t, f.Evidence, "create161-fault-"+mode, map[string]any{"outcome": out, "later": later, "no_replay": true})
		})
	}
}

func TestNativeInfluxExplicitExecutionWaitsForOriginalPreconnect(t *testing.T) {
	f := native(t)
	ctx := context.Background()
	for _, mode := range []string{"run", "cancel", "release"} {
		t.Run(mode, func(t *testing.T) {
			cfg := f.Fault
			cfg.Config.URLParams += "&prepare161=" + mode
			s, err := OpenScopedSession(ctx, 161, cfg.Config, cfg.Secret, InfluxQL)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			l, err := s.ReserveQuery(161)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Release()
			write := func(name string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(f.Evidence, "prepare161-"+name+"-"+mode), []byte("owned synchronization"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			write("arm")
			prepared := make(chan error, 1)
			go func() { prepared <- l.Preconnect(ctx) }()
			deadline := time.Now().Add(20 * time.Second)
			for {
				if _, err := os.Stat(filepath.Join(f.Evidence, "prepare161-started-"+mode)); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("native probe did not reach original gateway")
				}
				time.Sleep(5 * time.Millisecond)
			}
			call, cancel := context.WithCancel(ctx)
			defer cancel()
			type reply struct {
				Result contract.SQLResult
				Error  error
			}
			executed := make(chan reply, 1)
			go func() {
				result, err := l.Execute(call, cfg.Database, `CREATE DATABASE "create161_prepared_`+mode+`"`)
				executed <- reply{result, err}
			}()
			select {
			case out := <-executed:
				t.Fatal("explicit execution did not wait for its original preconnect", out.Error)
			case <-time.After(50 * time.Millisecond):
			}
			if mode == "cancel" {
				cancel()
			}
			if mode == "release" {
				l.Release()
			}
			if mode == "run" {
				write("release")
			}
			var out reply
			select {
			case out = <-executed:
			case <-time.After(15 * time.Second):
				t.Fatal("execution waiter did not settle")
			}
			if mode == "run" {
				if out.Error != nil || out.Result.NativeJSON == "" {
					t.Fatal("explicit post-probe execution failed", out.Error)
				}
			} else {
				if out.Error == nil || out.Result.NativeJSON != "" {
					t.Fatal("canceled/released waiter submitted SQL", out.Error)
				}
			}
			if mode != "run" {
				write("release")
			}
			select {
			case err := <-prepared:
				if mode != "release" && err != nil {
					t.Fatal("original probe failed", err)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("probe did not acknowledge completion")
			}
			evidence(t, f.Evidence, "prepare161-"+mode, map[string]any{"mode": mode, "result": out.Result, "not_submitted": mode != "run", "original_probe_settled": true})
		})
	}
}
