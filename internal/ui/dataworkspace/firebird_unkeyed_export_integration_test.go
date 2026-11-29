package dataworkspace

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestFirebirdNativeSharedGridUnkeyedExportSnapshots(t *testing.T) {
	f, c, provider := firebirdGridSetup(t)
	ctx := context.Background()
	current, e := provider.OpenManaged(ctx, 10510, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer current.Close()
	active := Session{ProfileID: 10510, Generation: 1, Connected: true}
	runtime := contract.ComposeData(current)
	var stream func(context.Context, contract.DataExportRequest, func(contract.DataExportRecord) error) error
	s := New(Dependencies{Session: func() Session { return active }, RuntimeFor: func(int64) Runtime {
		r := runtime
		if stream != nil {
			r.ExportStream = stream
		}
		return r
	}})
	defer s.CloseAll()
	d := s.OpenObject(10510, current.Namespace("").Object("table", "UNKEYED_UI105"), current.Capabilities())
	wait := func(done func() bool) {
		t.Helper()
		deadline := time.Now().Add(45 * time.Second)
		for !done() && time.Now().Before(deadline) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if !done() {
			t.Fatal("original export not settled")
		}
	}
	s.Load(ui.Services{}, d, false)
	wait(func() bool { return !d.loading })
	if d.err != "" || len(d.page.Rows) != 5 || d.page.RowRefs[0] != nil || mysqlDataCanEdit(d, 0, 0) || d.page.RowSnapshots[0] == nil || d.page.RowSnapshots[0].ReadToken == "" {
		t.Fatal("unkeyed grid identity/edit state", d.err)
	}
	want := make([]byte, 1<<20)
	for i := range want {
		want[i] = byte(i)
	}
	for _, scope := range []string{"selection", "page"} {
		d.selectedRow = 1
		s.openDataExport(d)
		d.transfer.Scope = scope
		d.transfer.Format = "JSON"
		d.transfer.Options = mysqlDataSourceDefaults("JSON")
		d.transfer.ExportPath = filepath.Join(f.Directory, "grid-unkeyed105-"+scope+".json")
		s.startDataExport(ui.Services{}, d)
		wait(func() bool { return !d.transfer.Busy })
		parsed := readFirebirdExportFile(t, d.transfer.ExportPath, "JSON")
		count := 1
		if scope == "page" {
			count = 5
		}
		if d.transfer.Err != "" || !d.transfer.Completed || len(parsed) != count || parsed[0]["RAW"] == nil || *parsed[0]["RAW"] != "0x"+hex.EncodeToString(want) || parsed[0]["TXT"] == nil || *parsed[0]["TXT"] != strings.Repeat("猫😀\x00'--", 8192) {
			t.Fatal("complete original unkeyed values", scope, d.transfer.Err)
		}
		s.closeDataTransfer(d)
	}
	s.openDataExport(d)
	d.transfer.Scope = "page"
	d.transfer.Format = "SQL"
	d.transfer.Options = mysqlDataSourceDefaults("SQL")
	d.transfer.ExportPath = filepath.Join(f.Directory, "grid-unkeyed105.sql")
	d.transfer.Step = 4
	s.startDataExport(ui.Services{}, d)
	wait(func() bool { return !d.transfer.Busy })
	if d.transfer.Err != "" || !d.transfer.Completed {
		t.Fatal("unkeyed native SQL", d.transfer.Err)
	}
	captureFirebirdWrite(t, s, d, f.Directory, "unkeyed105-complete")
	s.closeDataTransfer(d)
	// Hold an actual original native export after its first row while UI state
	// changes and another profile is active. Workers must keep captured tokens.
	entered, resume := make(chan struct{}), make(chan struct{})
	stream = func(ctx context.Context, request contract.DataExportRequest, sink func(contract.DataExportRecord) error) error {
		count := 0
		return runtime.ExportStream(ctx, request, func(r contract.DataExportRecord) error {
			if e := sink(r); e != nil {
				return e
			}
			count++
			if count == 1 {
				close(entered)
				<-resume
			}
			return nil
		})
	}
	s.openDataExport(d)
	d.transfer.Scope = "page"
	d.transfer.Format = "JSON"
	d.transfer.ExportPath = filepath.Join(f.Directory, "grid-unkeyed105-parked.json")
	s.startDataExport(ui.Services{}, d)
	select {
	case <-entered:
	case <-time.After(30 * time.Second):
		t.Fatal("native export not entered")
	}
	originalToken := d.page.RowSnapshots[1].ReadToken
	d.page.RowSnapshots[1].ReadToken = "later UI token"
	d.transfer.Included["RAW"] = false
	active.ProfileID = 10599
	close(resume)
	deadline := time.Now().Add(30 * time.Second)
	for len(d.transfer.Results) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	s.Consume(ui.Services{})
	if !d.transfer.Busy || d.transfer.Completed {
		t.Fatal("parked export applied to foreign profile")
	}
	active.ProfileID = 10510
	wait(func() bool { return !d.transfer.Busy })
	if !d.transfer.Completed || d.transfer.Err != "" {
		t.Fatal("captured read tokens changed", d.transfer.Err)
	}
	d.page.RowSnapshots[1].ReadToken = originalToken
	s.closeDataTransfer(d)
	stream = nil
	// A stale physical observation must preserve the existing atomic file.
	q, e := current.ReserveQuery(10510)
	if e != nil {
		t.Fatal(e)
	}
	key := strings.Split(d.page.RowSnapshots[0].ReadToken, ":")[1]
	if _, e = q.Execute(ctx, c.Database, "UPDATE UNKEYED_UI105 SET TXT='changed after observation' WHERE RDB$DB_KEY=X'"+key+"'"); e != nil {
		t.Fatal(e)
	}
	q.Release()
	target := filepath.Join(f.Directory, "grid-unkeyed105-original.json")
	before := []byte("original destination\n")
	if e = os.WriteFile(target, before, 0600); e != nil {
		t.Fatal(e)
	}
	d.selectedRow = 0
	s.openDataExport(d)
	d.transfer.Scope = "selection"
	d.transfer.Format = "JSON"
	d.transfer.ExportPath = target
	d.transfer.Step = 4
	s.startDataExport(ui.Services{}, d)
	wait(func() bool { return !d.transfer.Busy })
	after, e := os.ReadFile(target)
	if e != nil || !bytes.Equal(after, before) || d.transfer.Completed || d.transfer.Err == "" || d.nativeExportReceipt.JSON == "" {
		t.Fatal("changed physical row silently refreshed", e)
	}
	captureFirebirdWrite(t, s, d, f.Directory, "unkeyed105-changed")
	originalReceipt := d.nativeExportReceipt.JSON
	s.Close(d)
	if d.nativeExportReceipt.JSON != "" {
		t.Fatal("closed token export receipt retained")
	}
	raw, _ := json.Marshal(map[string]any{"native_desktop": false, "original_snapshot_parked": true, "complete_selection_page_sql": true, "read_token_does_not_enable_editing": true, "original_failure": json.RawMessage(originalReceipt)})
	if e = os.WriteFile(filepath.Join(f.Directory, "grid-unkeyed105.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
