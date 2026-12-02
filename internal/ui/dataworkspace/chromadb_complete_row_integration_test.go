package dataworkspace

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/chromadb"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestChromaNativeDataCompletePageExportAndStaleDestination(t *testing.T) {
	if os.Getenv("NYADB_CHROMA_IT") != "1" {
		t.Skip("requires owned original ChromaDB")
	}
	cfg := connections.ChromaConfig{Endpoint: os.Getenv("NYADB_CHROMA_ENDPOINT"), Auth: "token"}
	secret, dir := os.Getenv("NYADB_CHROMA_TOKEN"), os.Getenv("NYADB_CHROMA_EVIDENCE")
	if cfg.Endpoint == "" || secret == "" || dir == "" {
		t.Fatal("incomplete fixture")
	}
	ctx := context.Background()
	admin, e := chromadb.Open(ctx, cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close()
	prefix := "/api/v2/tenants/default_tenant/databases/default_database/collections"
	run := func(path string, body any) {
		t.Helper()
		raw, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = admin.Do(ctx, chromadb.Request{Method: "POST", Path: path, Body: raw}); e != nil {
			t.Fatal("native fixture", e)
		}
	}
	run(prefix, map[string]any{"name": "native136-complete"})
	collection, _, e := admin.Collection(ctx, "native136-complete")
	if e != nil {
		t.Fatal(e)
	}
	memo := strings.Repeat("猫😀", 1100)
	run(prefix+"/"+collection.ID+"/add", map[string]any{"ids": []string{"original"}, "embeddings": [][]int{{1, 0}}, "documents": []string{memo}, "metadatas": []any{map[string]any{"big": json.Number("9007199254740993")}}})
	handle, e := chromadb.OpenScopedSession(ctx, 136, cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	defer handle.Close()
	object := handle.Namespace("default_database").Object("collection", collection.ID)
	active := Session{ProfileID: 136, Generation: 1, Connected: true}
	runtime := contract.ComposeData(handle)
	s := New(Dependencies{Session: func() Session { return active }, SessionFor: func(int64) Session { return active }, RuntimeFor: func(int64) Runtime { return runtime }})
	defer s.CloseAll()
	d := s.OpenObject(1, object, handle.Capabilities())
	wait := func() {
		t.Helper()
		end := time.Now().Add(30 * time.Second)
		for d.Busy() && time.Now().Before(end) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		if d.Busy() || d.err != "" {
			t.Fatal("native document did not settle", d.err)
		}
	}
	s.Load(ui.Services{}, d, false)
	wait()
	if len(d.page.Rows) != 1 || !d.page.Rows[0][1].Truncated || len([]rune(d.page.Rows[0][1].Text)) != 1024 {
		t.Fatal("fixture must require a complete original row")
	}
	export := func(path string) {
		t.Helper()
		s.openDataExport(d)
		d.transfer.ExportPath, d.transfer.Format = path, "CSV"
		d.transfer.Included = map[string]bool{"id": true, "document": true, "metadata": true, "embedding": true, "uri": true}
		s.startDataExport(ui.Services{}, d)
		wait()
	}
	path := filepath.Join(dir, "native136-ui-complete.csv")
	export(path)
	raw, e := os.ReadFile(path)
	if e != nil || !d.transfer.Completed || d.transfer.Err != "" {
		t.Fatal("complete native page export failed", e, d.transfer.Err)
	}
	rows, e := csv.NewReader(bytes.NewReader(raw)).ReadAll()
	if e != nil || len(rows) != 2 || len(rows[1]) != 5 || rows[1][0] != "original" || rows[1][1] != memo || !strings.Contains(rows[1][2], "9007199254740993") || rows[1][4] != `\N` {
		t.Fatal("complete CSV lost original values", e)
	}
	full, e := s.runtimeFor(d).RowReader(ctx, object.ProfileID, object.Schema, object.Name, *d.page.RowRefs[0])
	if e != nil || !dataCompleteRowMatches(d.page.RowSnapshots[0], full) || !reflect.DeepEqual(full.PreviewSnapshot, d.page.RowSnapshots[0]) || !reflect.DeepEqual(full.Snapshot.Fingerprints, d.page.RowSnapshots[0].Fingerprints) {
		t.Fatal("complete row cannot prove original preview", e)
	}
	if full.Snapshot.Metadata == "" || full.Snapshot.Original[1].Text != memo || full.Snapshot.Original[4].Kind != contract.Null {
		t.Fatal("complete typed snapshot lost")
	}
	s.closeDataTransfer(d)
	run(prefix+"/"+collection.ID+"/update", map[string]any{"ids": []string{"original"}, "documents": []string{memo + "changed suffix"}, "embeddings": [][]int{{1, 0}}})
	stalePath := filepath.Join(dir, "native136-ui-stale.csv")
	const original = "preserve original destination"
	if e = os.WriteFile(stalePath, []byte(original), 0600); e != nil {
		t.Fatal(e)
	}
	export(stalePath)
	preserved, e := os.ReadFile(stalePath)
	if e != nil || string(preserved) != original || d.transfer.Err == "" || d.transfer.Completed {
		t.Fatal("stale original observation replaced destination", e, d.transfer.Err)
	}
	evidence, e := json.MarshalIndent(map[string]any{"object": object, "complete_row": full, "preview": d.page.RowSnapshots[0], "complete_export": true, "stale_destination_preserved": true}, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "native136-complete.json"), evidence, 0600); e != nil {
		t.Fatal(e)
	}
}
