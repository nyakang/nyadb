package dataworkspace

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestManticoreNativePublicExportAtomicFileParkingAndReceipts(t *testing.T) {
	f := manticorefixture.Read(t)
	ctx := context.Background()
	m := dbruntime.New()
	dbruntime.RegisterBuiltins(m, nil)
	defer m.Close()
	p := f.Profile(t, 9721)
	native, e := m.ConnectSession(ctx, p, f.Secret())
	if e != nil {
		t.Fatal(e)
	}
	q, e := native.(contract.QueryProvider).ReserveQuery(9721)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Release()
	run := func(sql string) error { _, e := q.Execute(ctx, "Manticore", sql); return e }
	must := func(sql string) {
		t.Helper()
		if e := run(sql); e != nil {
			t.Fatal(sql, e)
		}
	}
	active := Session{ProfileID: p.ID, Generation: native.Generation(), Connected: true}
	status := "original status"
	s := New(Dependencies{Session: func() Session { return active }, SessionFor: func(id int64) Session {
		return Session{ProfileID: id, Generation: m.Generation(id), Connected: m.IsConnected(id)}
	}, RuntimeFor: func(id int64) Runtime {
		session, e := m.Session(id)
		if e != nil {
			return Runtime{}
		}
		return contract.ComposeData(session)
	}, Status: func(v string) { status = v }})
	defer s.CloseAll()
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	defer i18n.SetLocaleFunc(nil)
	wait := func(done func() bool) {
		t.Helper()
		until := time.Now().Add(20 * time.Second)
		for !done() && time.Now().Before(until) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if !done() {
			t.Fatal("original export UI did not settle")
		}
	}
	var evidence []map[string]any
	for index, kind := range []string{"topology", "schema", "partial"} {
		t.Run(kind, func(t *testing.T) {
			name := fmt.Sprintf("nyadb_export_ui97_%d", time.Now().UnixNano())
			table := name + "_dist"
			other := name + "_other"
			must("CREATE TABLE " + name + " (title text,qty integer)")
			defer must("DROP TABLE " + name)
			must("CREATE TABLE " + other + " (title text,qty integer)")
			defer must("DROP TABLE " + other)
			must("INSERT INTO " + name + " (id,title,qty) VALUES (1,'original 猫',7),(2,'second',8)")
			options := "local='" + name + "'"
			if kind == "partial" {
				options += " agent='127.0.0.1:9:absent' agent_connect_timeout='100' agent_query_timeout='100'"
			}
			must("CREATE TABLE " + table + " type='distributed' " + options)
			defer must("DROP TABLE " + table)
			d := s.OpenObject(uint64(9721+index), m.Namespace(p.ID, "Manticore").Object("table", table), contract.ComposeData(native).Capabilities)
			if d == nil || d.runtimeLease == nil {
				t.Fatal("public data lease absent")
			}
			defer s.Close(d)
			s.Load(ui.Services{}, d, false)
			wait(func() bool { return !d.loading })
			if d.err != "" || d.page == nil {
				t.Fatal(d.err)
			}
			readReceipt := d.page.NativeReadJSON
			runtime := *d.boundRuntime
			started := make(chan struct{})
			release := make(chan struct{})
			s.Exporter = func(ctx context.Context, id int64, db, table string, o contract.DataOptions, fields []string, sink func([]contract.DataValue) error) error {
				close(started)
				<-release
				emitted := 0
				return runtime.Exporter(ctx, id, db, table, o, fields, func(values []contract.DataValue) error {
					if e := sink(values); e != nil {
						return e
					}
					emitted++
					if emitted == 1 {
						if kind == "topology" {
							if e := run("DROP TABLE " + table); e != nil {
								return e
							}
							return run("CREATE TABLE " + table + " type='distributed' local='" + name + "' local='" + other + "'")
						}
						if kind == "schema" {
							return run("ALTER TABLE " + name + " ADD COLUMN changed integer")
						}
					}
					return nil
				})
			}
			s.openDataExport(d)
			d.transfer.Scope = "all"
			d.transfer.Format = "CSV"
			d.transfer.Step = 4
			path := filepath.Join(t.TempDir(), "original.csv")
			before := []byte("original destination must survive\n")
			if e = os.WriteFile(path, before, 0600); e != nil {
				t.Fatal(e)
			}
			d.transfer.ExportPath = path
			tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, d); s.Modals(c) }, 1280, 800)
			tt.Frame()
			tt.SetClipboard("foreign clipboard")
			s.startDataExport(ui.Services{}, d)
			select {
			case <-started:
			case <-time.After(10 * time.Second):
				t.Fatal("real export not started")
			}
			active.ProfileID = 9999
			status = "foreign status"
			close(release)
			until := time.Now().Add(20 * time.Second)
			for len(d.transfer.Results) == 0 && time.Now().Before(until) {
				time.Sleep(time.Millisecond)
			}
			s.Consume(ui.Services{})
			if !d.transfer.Busy || d.nativeExportReceipt.JSON != "" || status != "foreign status" {
				t.Fatal("foreign profile consumed original failure")
			}
			active.ProfileID = p.ID
			wait(func() bool { return !d.transfer.Busy })
			if d.transfer.Completed || d.transfer.Err == "" || d.nativeExportReceipt.JSON == "" || d.page.NativeReadJSON != readReceipt || status != "foreign status" {
				t.Fatal("failed export published completion", d.transfer.Err, status)
			}
			after, e := os.ReadFile(path)
			if e != nil || string(after) != string(before) {
				t.Fatal("original destination replaced", e)
			}
			left, e := filepath.Glob(filepath.Join(filepath.Dir(path), ".nyadb-export-*"))
			if e != nil || len(left) != 0 {
				t.Fatal("partial temporary file retained", left, e)
			}
			if tt.Clipboard() != "foreign clipboard" {
				t.Fatal("export changed foreign clipboard")
			}
			original := d.nativeExportReceipt.JSON
			var receipt struct {
				Reason      string
				RowsEmitted int64
				Complete    bool
			}
			if json.Unmarshal([]byte(original), &receipt) != nil || receipt.Complete {
				t.Fatal(original)
			}
			for _, lang := range []string{"zh-Hans", "en"} {
				i18n.SetLocaleFunc(func() string { return lang })
				tt.SetLocale(lang)
				tt.Frame()
				if !tt.HasText(dataExportFailureText(receipt.Reason)) {
					t.Fatal("export failure did not follow active language", tt.Texts())
				}
				if err := tt.Click(locales.Text("复制完整导出失败回执")); err != nil {
					t.Fatal(err, tt.Texts())
				}
				if tt.Clipboard() != original {
					t.Fatal("copy changed original export receipt")
				}
				f.Screenshot(t, tt, lang+"-export-failure-"+kind)
			}
			outPath := filepath.Join(t.TempDir(), "failure.json")
			d.transfer.SaveDialog = func(mygo.SaveDialogOptions) (string, error) {
				return filepath.Join(outPath, "missing", "failure.json"), nil
			}
			if e := tt.Click(locales.Text("导出完整导出失败回执")); e != nil {
				t.Fatal(e)
			}
			wait(func() bool { return d.transfer.ReceiptExport.Results == nil })
			tt.Frame()
			if d.transfer.ReceiptExport.Err == "" || !tt.HasText(d.transfer.ReceiptExport.Err) {
				t.Fatal("receipt save error not visible", tt.Texts())
			}
			d.transfer.SaveDialog = func(mygo.SaveDialogOptions) (string, error) { return outPath, nil }
			if e := tt.Click(locales.Text("导出完整导出失败回执")); e != nil {
				t.Fatal(e)
			}
			wait(func() bool { return d.transfer.ReceiptExport.Results == nil })
			saved, e := os.ReadFile(outPath)
			if e != nil || string(saved) != original || d.transfer.ReceiptExport.Err != "" {
				t.Fatal("receipt file differs", e)
			}
			s.closeDataTransfer(d)
			s.Exporter = nil
			if kind == "partial" {
				must("DROP TABLE " + table)
				must("CREATE TABLE " + table + " type='distributed' local='" + name + "'")
			}
			s.Load(ui.Services{}, d, true)
			wait(func() bool { return !d.loading })
			if d.err != "" || d.nativeExportReceipt.JSON != original {
				t.Fatal("later page repaired export failure", d.err)
			}
			s.openDataExport(d)
			d.transfer.Scope = "all"
			d.transfer.Format = "CSV"
			d.transfer.ExportPath = path
			s.startDataExport(ui.Services{}, d)
			wait(func() bool { return !d.transfer.Busy })
			if !d.transfer.Completed || d.transfer.Err != "" || d.nativeExportReceipt.JSON != original {
				t.Fatal("explicit retry did not preserve old failure", d.transfer.Err)
			}
			after, e = os.ReadFile(path)
			if e != nil || !strings.Contains(string(after), "original 猫") {
				t.Fatal("new explicit export incomplete", e)
			}
			evidence = append(evidence, map[string]any{"case": kind, "receipt": json.RawMessage(original), "original_file_preserved": true, "temporary_files_removed": true, "foreign_state_preserved": true, "copy_export_exact": true, "explicit_new_export": true})
			s.Close(d)
			if d.nativeExportReceipt.JSON != "" || d.runtimeLease != nil {
				t.Fatal("close retained export receipt/lease")
			}
		})
	}
	f.Evidence(t, "public-export-ui.json", evidence)
}

func TestManticoreNativePublicExportCancelReplacementAndJSONL(t *testing.T) {
	f := manticorefixture.Read(t)
	ctx := context.Background()
	var evidence []map[string]any
	for _, kind := range []string{"cancel", "replacement", "jsonl"} {
		t.Run(kind, func(t *testing.T) {
			m := dbruntime.New()
			dbruntime.RegisterBuiltins(m, nil)
			defer m.Close()
			p := f.Profile(t, 9731)
			control, e := m.ConnectSession(ctx, f.Profile(t, 9732), f.Secret())
			if e != nil {
				t.Fatal(e)
			}
			q, e := control.(contract.QueryProvider).ReserveQuery(9732)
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
			name := fmt.Sprintf("nyadb_export_ui_loss97_%d", time.Now().UnixNano())
			table := name + "_dist"
			run("CREATE TABLE " + name + " (title text,qty integer)")
			defer run("DROP TABLE " + name)
			run("INSERT INTO " + name + " (id,title,qty) VALUES (1,'original',7)")
			options := "local='" + name + "'"
			if kind == "jsonl" {
				options += " agent='127.0.0.1:9:absent' agent_connect_timeout='100' agent_query_timeout='100'"
			}
			run("CREATE TABLE " + table + " type='distributed' " + options)
			defer run("DROP TABLE " + table)
			gate := manticorefixture.NewPacketGate(t, f.Endpoint)
			gp := p
			host, port, e := net.SplitHostPort(gate.Endpoint())
			if e != nil {
				t.Fatal(e)
			}
			n, e := strconv.ParseUint(port, 10, 16)
			if e != nil {
				t.Fatal(e)
			}
			gp.Host, gp.Port = host, uint16(n)
			native, e := m.ConnectSession(ctx, gp, f.Secret())
			if e != nil {
				t.Fatal(e)
			}
			active := Session{ProfileID: p.ID, Generation: native.Generation(), Connected: true}
			s := New(Dependencies{Session: func() Session { return active }, SessionFor: func(id int64) Session {
				return Session{ProfileID: id, Generation: m.Generation(id), Connected: m.IsConnected(id)}
			}, RuntimeFor: func(id int64) Runtime {
				session, e := m.Session(id)
				if e != nil {
					return Runtime{}
				}
				return contract.ComposeData(session)
			}})
			defer s.CloseAll()
			d := s.OpenObject(9731, m.Namespace(p.ID, "Manticore").Object("table", table), contract.ComposeData(native).Capabilities)
			wait := func(done func() bool) {
				t.Helper()
				until := time.Now().Add(20 * time.Second)
				for !done() && time.Now().Before(until) {
					s.Consume(ui.Services{})
					time.Sleep(time.Millisecond)
				}
				s.Consume(ui.Services{})
				if !done() {
					t.Fatal("original UI export did not settle")
				}
			}
			s.Load(ui.Services{}, d, false)
			wait(func() bool { return !d.loading })
			if d.err != "" {
				t.Fatal(d.err)
			}
			readReceipt := d.page.NativeReadJSON
			path := filepath.Join(t.TempDir(), "original.dat")
			before := []byte("original destination\n")
			if e = os.WriteFile(path, before, 0600); e != nil {
				t.Fatal(e)
			}
			var replacement contract.Session
			if kind == "jsonl" {
				s.SetFiles(func(string) (string, error) { return path, nil }, func(path string, write func(io.Writer) error) error { return mysqlDataAtomicFile(ctx, path, write) })
				s.ExportJSONL(ui.Services{}, d)
				wait(func() bool { return !d.export.Busy })
				if d.edit.Err == "" {
					t.Fatal("JSONL partial read succeeded")
				}
			} else {
				observed := gate.Arm("SELECT * FROM `Manticore`.`"+table+"` ORDER BY `id` ASC LIMIT 0,1000 OPTION max_matches=1000", "hold")
				s.openDataExport(d)
				d.transfer.Scope = "all"
				d.transfer.Format = "CSV"
				d.transfer.ExportPath = path
				s.startDataExport(ui.Services{}, d)
				select {
				case <-observed:
				case <-time.After(15 * time.Second):
					t.Fatal("native export response not observed")
				}
				if kind == "cancel" {
					s.stopDataTransfer(d)
					if !d.transfer.Busy || !d.transfer.Canceling {
						t.Fatal("cancel did not await original exporter")
					}
				} else {
					replacement, e = m.ConnectSession(ctx, p, f.Secret())
					if e != nil {
						t.Fatal(e)
					}
					active.Generation = replacement.Generation()
				}
				wait(func() bool { return !d.transfer.Busy })
				gate.Resume()
				if d.transfer.Completed || d.transfer.Err == "" {
					t.Fatal("failed export completed", d.transfer.Err)
				}
			}
			after, e := os.ReadFile(path)
			if e != nil || string(after) != string(before) {
				t.Fatal("failed original export replaced destination", e)
			}
			left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".nyadb-export-*"))
			if len(left) != 0 {
				t.Fatal(left)
			}
			original := d.nativeExportReceipt.JSON
			if original == "" || d.page.NativeReadJSON != readReceipt {
				t.Fatal("original receipt missing or read receipt overwritten")
			}
			var receipt struct {
				Reason   string
				Complete bool
			}
			if json.Unmarshal([]byte(original), &receipt) != nil || receipt.Complete {
				t.Fatal(original)
			}
			if kind == "jsonl" {
				run("DROP TABLE " + table)
				run("CREATE TABLE " + table + " type='distributed' local='" + name + "'")
			}
			if replacement == nil {
				replacement, e = m.ConnectSession(ctx, p, f.Secret())
				if e != nil {
					t.Fatal(e)
				}
			}
			evidence = append(evidence, map[string]any{"case": kind, "receipt": json.RawMessage(original), "original_file_preserved": true, "temporary_files_removed": true, "generation": native.Generation(), "replacement_generation": replacement.Generation()})
			s.Close(d)
			if d.nativeExportReceipt.JSON != "" || d.runtimeLease != nil || !m.IsConnected(p.ID) {
				t.Fatal("old close retained evidence or retired replacement")
			}
		})
	}
	f.Evidence(t, "public-export-ui-loss.json", evidence)
}
