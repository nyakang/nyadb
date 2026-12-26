package engines

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/queryplan"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func kwdbFixture(t *testing.T) (*Manager, *Session, connections.Profile) {
	t.Helper()
	if os.Getenv("NYADB_KWDB_IT") != "1" {
		t.Skip("requires explicit disposable KWDB fixture")
	}
	port := 26257
	if raw := os.Getenv("NYADB_KWDB_PORT"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1024 || parsed > 65535 {
			t.Fatal("invalid NYADB_KWDB_PORT")
		}
		port = parsed
	}
	p, _ := connections.Defaults(connections.KWDB)
	p.ID, p.Name, p.Host, p.Port, p.Database, p.Username = 9186, "KWDB fixture", "127.0.0.1", uint16(port), "defaultdb", "root"
	m := NewManager()
	t.Cleanup(func() { _ = m.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := m.Connect(ctx, p, os.Getenv("NYADB_KWDB_PASSWORD")); err != nil {
		t.Fatal(err)
	}
	s, err := m.Session(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	return m, s, p
}

func TestKWDBNativeMetadataDataEditImportExportAndRecoveryFixture(t *testing.T) {
	m, s, p := kwdbFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	l, err := s.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run := func(sql string) contract.SQLResult {
		t.Helper()
		out, err := l.Execute(ctx, sql)
		if err != nil {
			t.Fatalf("KWDB SQL %q: %v", sql, err)
		}
		return out
	}
	schema := fmt.Sprintf("nyadb_kwdb_%d", time.Now().UnixNano())
	run("CREATE SCHEMA " + quote(schema))
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_, _ = s.db.ExecContext(cleanup, "DROP SCHEMA "+quote(schema)+" CASCADE")
	}()
	o := s.Namespace(schema).Object("table", "records")
	table := qualified(o)
	run("CREATE TABLE " + table + " (id INT PRIMARY KEY, note STRING, amount DECIMAL(20,4), payload BYTES)")
	run("INSERT INTO " + table + " VALUES (1,'before',12.3400,decode('00ff','hex')),(2,'second',5.0000,NULL)")
	objects, err := s.Browse(ctx, s.Namespace(schema))
	if err != nil || len(objects) != 1 || objects[0].Ref.Name != "records" || objects[0].Engine != "KWDB" {
		t.Fatalf("KWDB object metadata: %v %#v", err, objects)
	}
	meta, err := s.TableMetadata(ctx, o)
	if err != nil || !meta.Editable || len(meta.Columns) != 4 || len(meta.Indexes) == 0 {
		t.Fatalf("KWDB table metadata: %v %#v", err, meta)
	}
	d := s.DataRuntime()
	page, err := d.AdvancedLoader(ctx, p.ID, schema, "records", contract.DataOptions{Object: o, Limit: 10, UseKeyset: true})
	if err != nil || len(page.Rows) != 2 || page.Rows[0][2].Value.Kind != contract.Decimal || page.Rows[0][3].Value.Kind != contract.Binary {
		t.Fatalf("KWDB typed page: %v %#v", err, page)
	}
	row, err := d.RowReader(ctx, p.ID, schema, "records", *page.RowRefs[0])
	if err != nil {
		t.Fatal(err)
	}
	edit := contract.DataEdit{Kind: "update", Original: row.Snapshot, Values: map[string]contract.DataValue{"note": {Kind: contract.Text, Text: "after"}}}
	saved, err := d.Saver(ctx, p.ID, schema, "records", []contract.DataEdit{edit})
	if err != nil || !saved.CommitConfirmed || !saved.Verified || saved.Applied != 1 {
		t.Fatalf("KWDB verified update: %v %#v", err, saved)
	}
	if _, err = d.Saver(ctx, p.ID, schema, "records", []contract.DataEdit{edit}); !errors.Is(err, ErrConflict) {
		t.Fatalf("KWDB stale update accepted: %v", err)
	}
	if count, err := d.Count(ctx, p.ID, schema, "records"); err != nil || count != 2 {
		t.Fatalf("KWDB count: %v %d", err, count)
	}
	var exported strings.Builder
	if err := d.Exporter(ctx, p.ID, schema, "records", contract.DataOptions{}, []string{"note"}, func(values []contract.DataValue) error {
		if len(values) != 1 {
			return errors.New("unexpected export shape")
		}
		exported.WriteString(values[0].Text)
		return nil
	}); err != nil || !strings.Contains(exported.String(), "after") {
		t.Fatalf("KWDB export: %v %q", err, exported.String())
	}
	if _, err := queryplan.Build("kwdb", "SELECT * FROM "+table); !errors.Is(err, contract.ErrUnsupported) {
		t.Fatalf("KWDB EXPLAIN unexpectedly supported: %v", err)
	}
	old := s
	l.Close()
	if err := m.Connect(ctx, p, os.Getenv("NYADB_KWDB_PASSWORD")); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Reserve(ctx); !errors.Is(err, ErrRevoked) {
		t.Fatalf("KWDB old session survived reconnect: %v", err)
	}
}
