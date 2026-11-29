package dataworkspace

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestFirebirdNativeSharedGridSelectedAndSQLExports(t *testing.T) {
	f, c, provider := firebirdGridSetup(t)
	ctx := context.Background()
	current, e := provider.OpenManaged(ctx, 10410, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer current.Close()
	active := Session{ProfileID: 10410, Generation: 1, Connected: true}
	s := New(Dependencies{Session: func() Session { return active }, RuntimeFor: func(int64) Runtime { return contract.ComposeData(current) }})
	defer s.CloseAll()
	wait := func(d *Document) {
		t.Helper()
		deadline := time.Now().Add(45 * time.Second)
		for (d.loading || d.transfer.Busy) && time.Now().Before(deadline) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if d.loading || d.transfer.Busy || d.err != "" || d.transfer.Err != "" {
			t.Fatal("original export failed", d.err, d.transfer.Err)
		}
	}
	for i, table := range []string{"EXPORT103", "SQL Types104", "SQL_DEFAULT104"} {
		d := s.OpenObject(uint64(10410+i), current.Namespace("").Object("table", table), current.Capabilities())
		s.Load(ui.Services{}, d, false)
		wait(d)
		if i == 0 {
			for _, scope := range []string{"selection", "page"} {
				d.selectedRow = 0
				s.openDataExport(d)
				d.transfer.Scope = scope
				d.transfer.Format = "JSON"
				d.transfer.ExportPath = filepath.Join(f.Directory, "grid-selected104-"+scope+".json")
				s.startDataExport(ui.Services{}, d)
				wait(d)
				parsed := readFirebirdExportFile(t, d.transfer.ExportPath, "JSON")
				want := make([]byte, 1<<20)
				for j := range want {
					want[j] = byte(j)
				}
				if !d.transfer.Completed || len(parsed) == 0 || parsed[0]["RAW"] == nil || *parsed[0]["RAW"] != "0x"+hex.EncodeToString(want) {
					t.Fatal("large selected/page bytes")
				}
				s.closeDataTransfer(d)
			}
		}
		s.openDataExport(d)
		d.transfer.Scope = "page"
		d.transfer.Format = "SQL"
		d.transfer.Step = 4
		d.transfer.Options = mysqlDataSourceDefaults("SQL")
		d.transfer.ExportPath = filepath.Join(f.Directory, fmt.Sprintf("grid-sql104-%d.sql", i))
		s.startDataExport(ui.Services{}, d)
		wait(d)
		data, err := os.ReadFile(d.transfer.ExportPath)
		if err != nil || !d.transfer.Completed || !bytes.HasPrefix(data, []byte("INSERT INTO \"")) {
			t.Fatal("native SQL file", err)
		}
		if i == 1 {
			if bytes.Contains(data, []byte("\"computed\"")) || !bytes.Contains(data, []byte("OVERRIDING SYSTEM VALUE")) {
				t.Fatal("generated column policy")
			}
			captureFirebirdWrite(t, s, d, f.Directory, "sql104-complete")
		}
		s.Close(d)
	}
	// The larger raw row fits export limits, but its hex SQL cannot be replayed.
	// Fail before atomically replacing the original destination.
	d := s.OpenObject(10420, current.Namespace("").Object("table", "SQL_OVER104"), current.Capabilities())
	s.Load(ui.Services{}, d, false)
	wait(d)
	path := filepath.Join(f.Directory, "grid-sql104-limit.sql")
	original := []byte("original destination\n")
	if e = os.WriteFile(path, original, 0600); e != nil {
		t.Fatal(e)
	}
	s.openDataExport(d)
	d.transfer.Scope = "all"
	d.transfer.Format = "SQL"
	d.transfer.ExportPath = path
	s.startDataExport(ui.Services{}, d)
	deadline := time.Now().Add(45 * time.Second)
	for d.transfer.Busy && time.Now().Before(deadline) {
		s.Consume(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	after, e := os.ReadFile(path)
	if e != nil || d.transfer.Busy || d.transfer.Completed || d.transfer.Err == "" || d.nativeExportReceipt.JSON == "" || !bytes.Equal(after, original) {
		t.Fatal("oversized native SQL replaced original file", e, d.transfer.Err)
	}
	s.Close(d)

}
