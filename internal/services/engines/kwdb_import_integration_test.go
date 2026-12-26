package engines

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestKWDBRejectsPostgreSQLFixture(t *testing.T) {
	pg := postgresDesignFixture(t)
	p := pg.backupProfile
	p.Kind, p.Name = connections.KWDB, "KWDB wrong product"
	m := NewManager()
	defer m.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := m.Connect(ctx, p, ""); !errors.Is(err, contract.ErrUnsupported) {
		t.Fatalf("expected rejection of PostgreSQL on the KWDB connection: %v", err)
	}
	if _, err := m.Session(p.ID); err == nil {
		t.Fatal("a misidentified server became a live session")
	}
}

func TestKWDBImportModesAndRollbackFixture(t *testing.T) {
	_, s, p := kwdbFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	schema := fmt.Sprintf("nyadb_kwdb_import_%d", time.Now().UnixNano())
	if _, err := s.db.ExecContext(ctx, "CREATE SCHEMA "+quote(schema)); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		if _, err := s.db.ExecContext(cleanup, "DROP SCHEMA "+quote(schema)+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	imports := s.DataImports()
	const table = "mixed records"
	name := qualified(s.Namespace(schema).Object("table", table))
	const exact = "9007199254740993.123456"
	first := importEdit(1, "原值")
	first.Values["amount"] = contract.DataValue{Kind: contract.Decimal, Text: exact}
	first.Values["payload"] = contract.DataValue{Kind: contract.Binary, Bytes: []byte{0, 255}}
	create := contract.DataImportRequest{NewTable: true, Columns: []contract.DataImportColumn{
		{Name: "id", Type: "BIGINT", PrimaryKey: true},
		{Name: "value", Type: "TEXT"},
		{Name: "amount", Type: "NUMERIC(25,6)", Nullable: true},
		{Name: "payload", Type: "BYTEA", Nullable: true},
	}, Edits: []contract.DataEdit{first}}
	result, err := imports.Importer(ctx, p.ID, schema, table, create)
	if err != nil || !result.Created || !result.Committed || result.CommitUncertain {
		t.Fatalf("create and import: %v %+v", err, result)
	}
	var amount, value string
	var payload []byte
	if err = s.db.QueryRowContext(ctx, "SELECT amount::text,value,payload FROM "+name+" WHERE id=1").Scan(&amount, &value, &payload); err != nil || amount != exact || value != "原值" || !bytes.Equal(payload, []byte{0, 255}) {
		t.Fatalf("loss of precision or encoding: %v %q %q %x", err, amount, value, payload)
	}
	run := func(mode string, skipErrors bool, rows ...contract.DataEdit) *contract.DataImportResult {
		t.Helper()
		r := contract.DataImportRequest{Mode: mode, ContinueOnError: skipErrors, Edits: rows}
		if mode != "append" && mode != "replace" {
			r.MatchColumns = []string{"id"}
		}
		result, err := imports.Importer(ctx, p.ID, schema, table, r)
		if err != nil || !result.Committed || result.CommitUncertain || len(result.Rows) != len(rows) {
			t.Fatalf("%s: %v %+v", mode, err, result)
		}
		return result
	}
	check := func(want string) {
		t.Helper()
		var got string
		if err := s.db.QueryRowContext(ctx, "SELECT string_agg(value, ',' ORDER BY id) FROM "+name).Scan(&got); err != nil || got != want {
			t.Fatalf("expected %q, got %q: %v", want, got, err)
		}
	}
	result = run("append", true, importEdit(2, "two"), importEdit(2, "duplicate"), importEdit(3, "three"))
	if result.Rows[1].Status != "failed" || result.Rows[2].Status != "committed" {
		t.Fatalf("savepoint recovery: %+v", result)
	}
	check("原值,two,three")
	run("update", false, importEdit(1, "one"), importEdit(4, "missing"))
	check("one,two,three")
	run("upsert", false, importEdit(2, "updated"), importEdit(4, "four"))
	check("one,updated,three,four")
	run("insert_missing", false, importEdit(1, "ignored"), importEdit(5, "five"))
	check("one,updated,three,four,five")
	run("delete", false, importEdit(3, "unused"))
	check("one,updated,four,five")
	result, err = imports.Importer(ctx, p.ID, schema, table, contract.DataImportRequest{Mode: "replace", Edits: []contract.DataEdit{importEdit(6, "temp"), importEdit(6, "duplicate")}})
	if err == nil || result.Committed || result.CommitUncertain || len(result.Rows) != 2 || result.Rows[0].Status != "rolled_back" {
		t.Fatalf("missing acknowledged rollback: %v %+v", err, result)
	}
	check("one,updated,four,five")
	run("replace", false, importEdit(7, "replaced"))
	check("replaced")
	create.Edits = []contract.DataEdit{first, first}
	result, err = imports.Importer(ctx, p.ID, schema, "rolled_back", create)
	if err == nil || result.Committed || result.Created || result.CommitUncertain || result.CreationUncertain {
		t.Fatalf("failed new-table import: %v %+v", err, result)
	}
	var exists bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=$1 AND table_name='rolled_back')", schema).Scan(&exists); err != nil || exists {
		t.Fatalf("uncommitted table exists after rollback: %v", err)
	}
	composite := qualified(s.Namespace(schema).Object("table", "composite"))
	if _, err := s.db.ExecContext(ctx, "CREATE TABLE "+composite+" (id INT, value STRING, twice INT AS (id*2) STORED, PRIMARY KEY(id,value))"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "INSERT INTO "+composite+"(id,value) VALUES (1,'a'),(1,'b')"); err != nil {
		t.Fatal(err)
	}
	bad := importEdit(9, "bad")
	bad.Values["twice"] = contract.DataValue{Kind: contract.Integer, Text: "18"}
	for _, request := range []contract.DataImportRequest{
		{Mode: "delete", MatchColumns: []string{"id"}, Edits: []contract.DataEdit{importEdit(1, "a")}},
		{Mode: "append", Edits: []contract.DataEdit{bad}},
	} {
		if result, err := imports.Importer(ctx, p.ID, schema, "composite", request); err == nil || result.Committed || result.CommitUncertain {
			t.Fatalf("unsafe import %s: %v %+v", request.Mode, err, result)
		}
	}
	result, err = imports.Importer(ctx, p.ID, schema, "composite", contract.DataImportRequest{
		Mode: "delete", MatchColumns: []string{"value", "id"}, Edits: []contract.DataEdit{importEdit(1, "a")},
	})
	if err != nil || !result.Committed || result.CommitUncertain {
		t.Fatalf("full composite match: %v %+v", err, result)
	}
	if err := s.db.QueryRowContext(ctx, "SELECT string_agg(value, ',') FROM "+composite).Scan(&value); err != nil || value != "b" {
		t.Fatalf("composite match affected unrelated rows: %q %v", value, err)
	}
}
