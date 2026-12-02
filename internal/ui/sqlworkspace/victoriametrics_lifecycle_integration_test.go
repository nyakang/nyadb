package sqlworkspace

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/victoriametrics"
)

func TestVictoriaMetricsNativeWorkspaceParkCancelFileAndExport(t *testing.T) {
	if os.Getenv("NYADB_VICTORIAMETRICS_IT") != "1" {
		t.Skip("owned native fixture required")
	}
	dir := os.Getenv("NYADB_VM_EVIDENCE")
	reports := map[string]any{}
	for _, mode := range []string{"park", "error", "loss", "cancel", "file", "export"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			session, e := victoriametrics.OpenScopedSession(ctx, 1412, connections.VictoriaMetricsConfig{Endpoint: os.Getenv("NYADB_VM_FAULT_ENDPOINT"), Auth: "basic", Username: "fixture"}, os.Getenv("NYADB_VM_PASSWORD"))
			if e != nil {
				t.Fatal(e)
			}
			defer session.Close()
			active := true
			runtime := EngineRuntime(func(id int64) (contract.Session, error) {
				if id != 1412 {
					return nil, contract.ErrRevoked
				}
				return session, nil
			})
			state := New(Dependencies{Runtime: func() Runtime { return runtime }, Connected: runtime.IsConnected, Active: func(*Document) bool { return active }, QueryDialect: func(int64) string { return "victoriametrics" }})
			defer state.CloseAll()
			source := fmt.Sprintf("label_set(native138_metric,\"fault\",\"fault141-%s\")", mode)
			if mode == "park" {
				source = "native138_metric[1h]"
			}
			if mode == "error" {
				source = "bad("
			}
			d := state.Open(14102, source, 1412, "metrics", false)
			state.Prepare(d)
			until := time.Now().Add(15 * time.Second)
			for d.Preparing() && time.Now().Before(until) {
				state.Consume()
				time.Sleep(time.Millisecond)
			}
			if d.Preparing() || d.Error() != "" {
				t.Fatal("preconnect", d.Error())
			}
			state.SetPersistence(nil, Files{OpenPath: func() (string, error) { return "original.metricsql", nil }, OpenReader: func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(source)), nil }, SavePath: func(string) (string, error) { return "original.zip", nil }, WriteStream: func(_ string, write func(io.Writer) error) error { return write(io.Discard) }}, nil)
			switch mode {
			case "file":
				state.RunFile(d)
			case "export":
				state.RunExport(d)
			default:
				state.Run(nil, d)
			}
			active = false
			unsent := "label_set(native138_metric,\"unsent\",\"must-not-replay141\")"
			d.Editor.Buffer.Set(unsent)
			if mode != "park" && mode != "error" {
				until = time.Now().Add(15 * time.Second)
				for {
					if _, e = os.Stat(filepath.Join(dir, "fault141-"+mode+".json")); e == nil {
						break
					}
					if time.Now().After(until) {
						t.Fatal("original native read missing")
					}
					time.Sleep(time.Millisecond)
				}
				if mode == "file" || mode == "export" {
					state.DisconnectProfile(1412)
				} else if mode == "cancel" {
					state.RequestCancel(d)
				}
				if !d.Loading() {
					t.Fatal("original acknowledgement bypassed")
				}
			}
			until = time.Now().Add(15 * time.Second)
			for len(d.results) == 0 && time.Now().Before(until) {
				time.Sleep(time.Millisecond)
			}
			if len(d.results) != 1 {
				t.Fatal("original completion missing")
			}
			state.Consume()
			state.Recover(d)
			if !d.Loading() || d.Result() != nil {
				t.Fatal("parked result consumed")
			}
			active = true
			state.Consume()
			if d.Loading() || d.Result() == nil || d.Editor.Buffer.String() != unsent {
				t.Fatal("original completion lost", d.Error())
			}
			original := d.Result().NativeJSON
			if original == "" || d.Result().Steps[0].SQL != source || d.Result().Recovery != nil {
				t.Fatal("original source/evidence changed")
			}
			switch mode {
			case "park":
				if d.Error() != "" || d.NeedsRecovery() || len(d.Result().Rows) != 3 {
					t.Fatal(d.Error())
				}
			case "error":
				if d.Error() == "" || d.NeedsRecovery() || d.Result().Steps[0].State != "failed" {
					t.Fatal("native error retired good lease", d.Error())
				}
			default:
				if !d.NeedsRecovery() || d.Result().Steps[0].State != "interrupted" {
					t.Fatal("lost reader silently recovered", d.Error())
				}
				state.Recover(d)
				until = time.Now().Add(15 * time.Second)
				for d.Preparing() && time.Now().Before(until) {
					state.Consume()
					time.Sleep(time.Millisecond)
				}
				if d.Preparing() || d.NeedsRecovery() || d.Error() != "" || d.Result().NativeJSON != original || d.Editor.Buffer.String() != unsent {
					t.Fatal("explicit recovery lost receipt or replayed", d.Error())
				}
			}
			d.Editor.Buffer.Set("native138_metric[1h]")
			d.Editor.Select(0, 0)
			state.Run(nil, d)
			until = time.Now().Add(15 * time.Second)
			for d.Loading() && time.Now().Before(until) {
				state.Consume()
				time.Sleep(time.Millisecond)
			}
			if d.Loading() || d.Error() != "" || len(d.Result().Rows) != 3 {
				t.Fatal("explicit new read failed", d.Error())
			}
			reports[mode] = map[string]any{"parked": true, "source_captured": true, "no_replay": true, "original": json.RawMessage(original), "fresh": json.RawMessage(d.Result().NativeJSON)}
		})
	}
	raw, e := json.MarshalIndent(reports, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "native141-lifecycle.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
