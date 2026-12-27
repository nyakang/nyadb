package turso

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func nativeTursoProfile(t *testing.T) connections.Profile {
	t.Helper()
	if os.Getenv("NYADB_TURSO_IT") != "1" {
		t.Skip("requires an explicitly owned libSQL/Turso fixture")
	}
	raw, err := os.ReadFile(filepath.Clean(os.Getenv("NYADB_TURSO_CONFIG")))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Host, Image, Version, Container string
		Port                            uint16
	}
	if json.Unmarshal(raw, &cfg) != nil || cfg.Host != "127.0.0.1" || cfg.Port == 0 || cfg.Container == "" {
		t.Fatal("fixture must identify a loopback libSQL product")
	}
	t.Logf("official Turso-compatible libSQL version=%s image=%s container=%s", cfg.Version, cfg.Image, cfg.Container)
	p, err := connections.Defaults(connections.Turso)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port, p.TLSMode = 893, "native Turso", cfg.Host, cfg.Port, "disable"
	return p
}
func nativeTursoTable() string { return "native_turso_" + strconv.FormatInt(time.Now().UnixNano(), 36) }

func TestNativeTursoLibSQLPipelineMetadataDataAndRecovery(t *testing.T) {
	p := nativeTursoProfile(t)
	s0, err := OpenSession(context.Background(), p, "")
	if err != nil {
		t.Fatal(err)
	}
	s := s0.(*Session)
	t.Cleanup(func() { _ = s.Close() })
	lease, err := s.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	table := nativeTursoTable()
	t.Cleanup(func() {
		if q, e := s.ReserveQuery(99); e == nil {
			_, _ = q.Execute(context.Background(), "main", "DROP TABLE IF EXISTS \""+table+"\"")
			q.Release()
		}
	})
	if _, err = lease.Execute(context.Background(), "main", "DROP TABLE IF EXISTS \""+table+"\""); err != nil {
		t.Fatal(err)
	}
	if _, err = lease.Execute(context.Background(), "main", "CREATE TABLE \""+table+"\" (id INTEGER PRIMARY KEY, note TEXT, amount REAL); INSERT INTO \""+table+"\" VALUES (1,'one',1.5),(2,'two',2.5)"); err != nil {
		t.Fatal(err)
	}
	ns, err := s.Namespaces(context.Background())
	if err != nil || len(ns) != 1 || ns[0].Label != "main" {
		t.Fatalf("namespaces=%+v err=%v", ns, err)
	}
	objects, err := s.Browse(context.Background(), s.Namespace("main"))
	var object contract.DBObject
	for _, candidate := range objects {
		if candidate.Name == table {
			object = candidate
			break
		}
	}
	if err != nil || object.Name != table {
		t.Fatalf("objects=%+v err=%v", objects, err)
	}
	meta, err := s.TableMetadata(context.Background(), object.Ref)
	if err != nil || len(meta.Columns) != 3 || meta.Columns[0].Name != "id" {
		t.Fatalf("metadata=%+v err=%v", meta, err)
	}
	runtime := s.DataRuntime()
	page, err := runtime.AdvancedLoader(context.Background(), p.ID, "main", table, contract.DataOptions{Object: object.Ref, Limit: 10})
	if err != nil || len(page.Rows) != 2 || len(page.RowSnapshots) != 2 || page.Rows[0][1].Value.Text != "one" {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	original := page.RowSnapshots[0]
	updated, err := runtime.Saver(context.Background(), p.ID, "main", table, []contract.DataEdit{{Kind: "update", Original: original, Values: map[string]contract.DataValue{"note": {Kind: contract.Text, Text: "updated"}}}})
	if err != nil || updated.Applied != 1 || !updated.CommitConfirmed {
		t.Fatalf("update=%+v err=%v", updated, err)
	}
	if _, err = runtime.Saver(context.Background(), p.ID, "main", table, []contract.DataEdit{{Kind: "update", Original: original, Values: map[string]contract.DataValue{"note": {Kind: contract.Text, Text: "stale"}}}}); !errors.Is(err, contract.ErrDataConflict) {
		t.Fatalf("stale update err=%v", err)
	}
	inserted, err := runtime.Saver(context.Background(), p.ID, "main", table, []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"id": {Kind: contract.Integer, Text: "3"}, "note": {Kind: contract.Text, Text: "three"}, "amount": {Kind: contract.Floating, Text: "3.5"}}}})
	if err != nil || inserted.Applied != 1 {
		t.Fatalf("insert=%+v err=%v", inserted, err)
	}
	page, err = runtime.AdvancedLoader(context.Background(), p.ID, "main", table, contract.DataOptions{Object: object.Ref, Limit: 10})
	if err != nil || len(page.Rows) != 3 {
		t.Fatalf("after insert=%+v err=%v", page, err)
	}
	deleted, err := runtime.Saver(context.Background(), p.ID, "main", table, []contract.DataEdit{{Kind: "delete", Original: page.RowSnapshots[2]}})
	if err != nil || deleted.Applied != 1 {
		t.Fatalf("delete=%+v err=%v", deleted, err)
	}
	count, err := runtime.Count(context.Background(), p.ID, "main", table)
	if err != nil || count != 2 {
		t.Fatalf("count=%d err=%v", count, err)
	}
	var out bytes.Buffer
	if err = runtime.JSONL(context.Background(), object.Ref, &out); err != nil || !bytes.Contains(out.Bytes(), []byte("updated")) {
		t.Fatalf("jsonl=%q err=%v", out.String(), err)
	}
	readOnly := p
	readOnly.ID++
	readOnly.TursoOptions.ReadOnly = true
	ro0, err := OpenSession(context.Background(), readOnly, "")
	if err != nil {
		t.Fatal(err)
	}
	ro := ro0.(*Session)
	if _, err = ro.DataRuntime().Saver(context.Background(), readOnly.ID, "main", table, []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"id": {Kind: contract.Integer, Text: "9"}}}}); !errors.Is(err, contract.ErrUnsupported) {
		t.Fatalf("read-only write err=%v", err)
	}
	_ = ro.Close()
}
