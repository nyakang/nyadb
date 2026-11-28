package dataworkspace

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

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestManticoreNativePublicRemoteExportFileParkingAndRecovery(t *testing.T) {
	f := manticorefixture.ReadLifecycle(t)
	ctx := context.Background()
	m := dbruntime.New()
	dbruntime.RegisterBuiltins(m, nil)
	defer m.Close()
	native, e := m.ConnectSession(ctx, f.Profile(t, 9821), f.Secret())
	if e != nil {
		t.Fatal(e)
	}
	q, e := native.(contract.QueryProvider).ReserveQuery(9821)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Release()
	remote, e := m.ConnectSession(ctx, f.Remote().Profile(t, 9822), f.Secret())
	if e != nil {
		t.Fatal(e)
	}
	rq, e := remote.(contract.QueryProvider).ReserveQuery(9822)
	if e != nil {
		t.Fatal(e)
	}
	defer rq.Release()
	run := func(q contract.QueryLease, sql string) {
		t.Helper()
		if _, e := q.Execute(ctx, "Manticore", sql); e != nil {
			t.Fatal(sql, e)
		}
	}
	name := fmt.Sprintf("nyadb_remote_ui98_%d", time.Now().UnixNano())
	a, b := name+"_a", name+"_b"
	run(q, "CREATE TABLE "+a+" (title text,qty integer)")
	run(rq, "CREATE TABLE "+b+" (title text,qty integer)")
	for start := 1; start <= 1001; start += 200 {
		var rows []string
		for id := start; id < start+200 && id <= 1001; id++ {
			rows = append(rows, fmt.Sprintf("(%d,'local 猫',7)", id))
		}
		run(q, "INSERT INTO "+a+" (id,title,qty) VALUES "+strings.Join(rows, ","))
	}
	run(rq, "INSERT INTO "+b+" (id,title,qty) VALUES (1002,'remote 猫',8),(1003,'remote two',9)")
	active := Session{ProfileID: 9821, Generation: native.Generation(), Connected: true}
	status := "unchanged"
	s := New(Dependencies{Session: func() Session { return active }, SessionFor: func(id int64) Session {
		return Session{ProfileID: id, Generation: m.Generation(id), Connected: m.IsConnected(id)}
	}, RuntimeFor: func(id int64) Runtime {
		ss, e := m.Session(id)
		if e != nil {
			return Runtime{}
		}
		return contract.ComposeData(ss)
	}, Status: func(v string) { status = v }})
	defer s.CloseAll()
	wait := func(done func() bool) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for !done() && time.Now().Before(deadline) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if !done() {
			t.Fatal("native remote UI did not settle")
		}
	}
	i18n.SetLocaleFunc(func() string { return "en" })
	defer i18n.SetLocaleFunc(nil)
	var evidence []map[string]any
	for index, kind := range []string{"mixed-csv", "remote-csv", "mixed-jsonl", "remote-jsonl"} {
		t.Run(kind, func(t *testing.T) {
			table := name + "_" + strings.ReplaceAll(kind, "-", "_")
			mixed := strings.HasPrefix(kind, "mixed")
			jsonl := strings.HasSuffix(kind, "jsonl")
			options := "agent='" + f.Agent() + ":" + b + "' agent_connect_timeout='100' agent_query_timeout='100'"
			want := 2
			stopAt := 1
			if mixed {
				options = "local='" + a + "' " + options
				want = 1003
				stopAt = 1000
			}
			run(q, "CREATE TABLE "+table+" type='distributed' "+options)
			d := s.OpenObject(uint64(9821+index), m.Namespace(9821, "Manticore").Object("table", table), contract.ComposeData(native).Capabilities)
			defer s.Close(d)
			s.Load(ui.Services{}, d, false)
			wait(func() bool { return !d.loading })
			if d.err != "" || d.page == nil {
				t.Fatal(d.err)
			}
			readReceipt := d.page.NativeReadJSON
			tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, d); s.Modals(c) }, 1280, 800)
			tt.SetLocale("en")
			tt.Frame()
			tt.SetClipboard("foreign clipboard")
			path := filepath.Join(t.TempDir(), "original.dat")
			before := []byte("existing destination must survive\n")
			if e = os.WriteFile(path, before, 0600); e != nil {
				t.Fatal(e)
			}
			started, release := make(chan struct{}), make(chan struct{})
			if jsonl {
				if _, e = f.RemoteAction(ctx, "stop"); e != nil {
					t.Fatal(e)
				}
				s.SetFiles(func(string) (string, error) { return path, nil }, func(path string, write func(io.Writer) error) error {
					close(started)
					<-release
					return mysqlDataAtomicFile(ctx, path, write)
				})
				s.ExportJSONL(ui.Services{}, d)
			} else {
				runtime := *d.boundRuntime
				s.Exporter = func(ctx context.Context, id int64, db, table string, o contract.DataOptions, fields []string, sink func([]contract.DataValue) error) error {
					close(started)
					<-release
					rows := 0
					return runtime.Exporter(ctx, id, db, table, o, fields, func(values []contract.DataValue) error {
						if e := sink(values); e != nil {
							return e
						}
						rows++
						if rows == stopAt {
							_, e := f.RemoteAction(ctx, "stop")
							return e
						}
						return nil
					})
				}
				s.openDataExport(d)
				d.transfer.Scope = "all"
				d.transfer.Format = "CSV"
				d.transfer.Step = 4
				d.transfer.ExportPath = path
				s.startDataExport(ui.Services{}, d)
			}
			select {
			case <-started:
			case <-time.After(15 * time.Second):
				t.Fatal("export not started")
			}
			active.ProfileID = 9999
			status = "foreign status"
			close(release)
			ready := func() bool {
				if jsonl {
					return len(d.export.Results) > 0
				}
				return len(d.transfer.Results) > 0
			}
			deadline := time.Now().Add(30 * time.Second)
			for !ready() && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if !ready() {
				t.Fatal("native export failure not returned")
			}
			s.Consume(ui.Services{})
			if !d.Busy() || d.nativeExportReceipt.JSON != "" || status != "foreign status" || tt.Clipboard() != "foreign clipboard" {
				t.Fatal("foreign profile consumed original failure")
			}
			active.ProfileID = 9821
			wait(func() bool { return !d.Busy() })
			// Recover the original owned source even if subsequent UI assertions fail.
			if _, e = f.RemoteAction(ctx, "start"); e != nil {
				t.Fatal(e)
			}
			original := d.nativeExportReceipt.JSON
			var receipt struct {
				Complete      bool
				RowsEmitted   int64
				Reason, Phase string
			}
			if original == "" || json.Unmarshal([]byte(original), &receipt) != nil || receipt.Complete || d.page.NativeReadJSON != readReceipt {
				t.Fatal("original export evidence missing or read overwritten")
			}
			if jsonl && d.edit.Err == "" || !jsonl && (d.transfer.Completed || d.transfer.Err == "") {
				t.Fatal("failed export completed")
			}
			actual, e := os.ReadFile(path)
			if e != nil || string(actual) != string(before) {
				t.Fatal("original destination changed", e)
			}
			leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".nyadb-export-*"))
			if len(leftovers) != 0 {
				t.Fatal(leftovers)
			}
			if !jsonl {
				s.closeDataTransfer(d)
			}
			d.nativeExportReceipt.Open = true
			for _, lang := range []string{"zh-Hans", "en"} {
				i18n.SetLocaleFunc(func() string { return lang })
				tt.SetLocale(lang)
				tt.Frame()
				if e := tt.Click(locales.Text("复制完整回执")); e != nil {
					t.Fatal(e)
				}
				if tt.Clipboard() != original {
					t.Fatal("native original receipt changed")
				}
				f.Screenshot(t, tt, lang+"-remote-export-"+kind)
			}
			d.nativeExportReceipt.Open = false
			s.Exporter = nil
			s.Load(ui.Services{}, d, true)
			wait(func() bool { return !d.loading })
			if d.err != "" || d.page.ReadWarning != "" || d.nativeExportReceipt.JSON != original {
				t.Fatal("explicit recovered page", d.err)
			}
			if jsonl {
				s.SetFiles(func(string) (string, error) { return path, nil }, func(path string, w func(io.Writer) error) error { return mysqlDataAtomicFile(ctx, path, w) })
				s.ExportJSONL(ui.Services{}, d)
			} else {
				s.openDataExport(d)
				d.transfer.Scope = "all"
				d.transfer.Format = "CSV"
				d.transfer.ExportPath = path
				s.startDataExport(ui.Services{}, d)
			}
			wait(func() bool { return !d.Busy() })
			actual, e = os.ReadFile(path)
			if e != nil || !strings.Contains(string(actual), "remote 猫") || len(strings.Split(strings.TrimSpace(string(actual)), "\n")) != want+map[bool]int{true: 0, false: 1}[jsonl] {
				t.Fatal("explicit export incomplete", e)
			}
			if d.nativeExportReceipt.JSON != original || m.Generation(9821) != active.Generation {
				t.Fatal("recovery changed original failure/session")
			}
			evidence = append(evidence, map[string]any{"case": kind, "original_failure": json.RawMessage(original), "original_file_preserved": true, "foreign_state_preserved": true, "explicit_recovered_rows": want, "original_generation_retained": true})
			s.Close(d)
			if d.runtimeLease != nil || d.nativeExportReceipt.JSON != "" {
				t.Fatal("old document retained lease/evidence")
			}
		})
	}
	f.Evidence(t, "public-remote-export-ui.json", evidence)
}
