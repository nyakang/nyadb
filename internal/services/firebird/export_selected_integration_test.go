package firebird

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
)

func TestFirebirdNativeSelectedExportsAndSQLReplay(t *testing.T) {
	f, store, c := fixture(t)
	ctx := context.Background()
	s, err := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 10401, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	page := func(table string) *contract.DataPage {
		t.Helper()
		p, e := s.dataPage(ctx, s.profileID, c.Database, table, contract.DataOptions{Limit: 20, SortColumn: "ID"})
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	p := page("EXPORT103")
	request := contract.DataExportRequest{Object: s.Namespace("").Object("table", "EXPORT103"), Rows: []*contract.RowSnapshot{p.RowSnapshots[2], p.RowSnapshots[0], p.RowSnapshots[1]}}
	var rows [][]contract.DataValue
	if err = s.exportStream(ctx, request, func(r contract.DataExportRecord) error { rows = append(rows, r.Values); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0][0].Text != "3" || rows[1][0].Text != "1" || len(rows[1][1].Bytes) != 1<<20 || rows[1][2].Text != strings.Repeat("\x00猫😀'--", 8192) || rows[2][0].Text != "2" {
		t.Fatal("complete ordered selection")
	}
	if _, err = s.readDataRow(ctx, s.profileID, c.Database, "EXPORT103", *p.RowRefs[0]); !errors.Is(err, contract.ErrDataEditLimit) {
		t.Fatal("editor limit was raised", err)
	}
	limit := page("EXPORT_LIMIT103")
	fields := []string{}
	for i := range 16 {
		fields = append(fields, fmt.Sprintf("B%d", i))
	}
	request = contract.DataExportRequest{Object: s.Namespace("").Object("table", "EXPORT_LIMIT103"), Rows: limit.RowSnapshots[:1], Fields: fields}
	emitted := 0
	if err = s.exportStream(ctx, request, func(r contract.DataExportRecord) error {
		emitted++
		for _, v := range r.Values {
			if len(v.Bytes) != 1<<20 {
				t.Fatal("bounded selection corrupt")
			}
		}
		return nil
	}); err != nil || emitted != 1 {
		t.Fatal("16MiB selected projection", err, emitted)
	}
	request.Fields = append(fields, "EXTRA")
	if err = s.exportStream(ctx, request, func(contract.DataExportRecord) error { t.Fatal("excess selected row emitted"); return nil }); !errors.Is(err, contract.ErrDataEditLimit) {
		t.Fatal("one byte over selection", err)
	}
	request.Fields = []string{"B0"}
	request.Rows = limit.RowSnapshots[1:]
	if err = s.exportStream(ctx, request, func(contract.DataExportRecord) error { t.Fatal("excess field emitted"); return nil }); !errors.Is(err, contract.ErrDataEditLimit) {
		t.Fatal("one byte over field", err)
	}
	// All native types and generated-column behavior are replayed by unchanged
	// Jaybird in the runner, against an independently attached fixture database.
	for i, table := range []string{"EXPORT103", "SQL Types104", "SQL_DEFAULT104"} {
		file, e := os.Create(filepath.Join(f.Directory, fmt.Sprintf("service-sql104-%d.sql", i)))
		if e != nil {
			t.Fatal(e)
		}
		e = s.exportStream(ctx, contract.DataExportRequest{Object: s.Namespace("").Object("table", table), SQL: true}, func(r contract.DataExportRecord) error { _, e := file.WriteString(r.SQL); return e })
		closeErr := file.Close()
		if e != nil || closeErr != nil {
			t.Fatal("native SQL", table, e, closeErr)
		}
	}
	q, err := s.ReserveQuery(uint64(s.profileID))
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	execute := func(sql string) {
		t.Helper()
		if _, e := q.Execute(ctx, c.Database, sql); e != nil {
			t.Fatal(e)
		}
	}
	// Find an exactly 8MiB native INSERT without changing the value limits.
	// Firebird itself rejects SQL beyond10MiB; the application's8MiB bound
	// must prevent exporting a file its original execution path cannot read.
	columns := []contract.StructureColumn{}
	values := []contract.DataValue{}
	defs := []string{}
	payload := make([]byte, 1<<20)
	for i := range payload {
		payload[i] = byte(i)
	}
	for i := range 4 {
		name := fmt.Sprintf("B%d", i)
		columns = append(columns, contract.StructureColumn{Name: name, DataType: "BLOB SUB_TYPE BINARY", ValueKind: contract.Binary, Nullable: true})
		values = append(values, contract.DataValue{Kind: contract.Binary, Binary: true, Bytes: payload})
		defs = append(defs, name+" BLOB SUB_TYPE BINARY")
	}
	columns = append(columns, contract.StructureColumn{Name: "FLAG", DataType: "BOOLEAN", ValueKind: contract.Boolean, Nullable: true})
	values = append(values, contract.DataValue{Kind: contract.Boolean, Text: "true"})
	defs = append(defs, "FLAG BOOLEAN")
	bound := s.Namespace("").Object("table", "SQL_BOUND104")
	lo, hi := 0, len(payload)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		values[3].Bytes = payload[:mid]
		_, e := exportInsert(bound, columns, values)
		if e == nil {
			lo = mid
		} else if errors.Is(e, errExportSQLLimit) {
			hi = mid - 1
		} else {
			t.Fatal(e)
		}
	}
	values[3].Bytes = payload[:lo]
	sql, e := exportInsert(bound, columns, values)
	if e != nil {
		t.Fatal(e)
	}
	flag := "TRUE"
	if len(sql) == sqltext.FirebirdMaxSourceBytes-1 {
		values[4].Text = "false"
		flag = "FALSE"
		sql, e = exportInsert(bound, columns, values)
	}
	if e != nil || len(sql) != sqltext.FirebirdMaxSourceBytes {
		t.Fatal("exact SQL source boundary", e, len(sql))
	}
	if statements, e := sqltext.SplitFirebird(sql); e != nil || len(statements) != 1 {
		t.Fatal("bounded SQL execution parser", e)
	}
	execute("CREATE TABLE SQL_BOUND104(" + strings.Join(defs, ",") + ")")
	execute(fmt.Sprintf("INSERT INTO SQL_BOUND104 SELECT B0,B1,B2,SUBSTRING(B3 FROM 1 FOR %d),%s FROM EXPORT_LIMIT103 WHERE ID=1", lo, flag))
	file, e := os.Create(filepath.Join(f.Directory, "service-sql104-3.sql"))
	if e != nil {
		t.Fatal(e)
	}
	e = s.exportStream(ctx, contract.DataExportRequest{Object: bound, SQL: true}, func(r contract.DataExportRecord) error {
		if len(r.SQL) != sqltext.FirebirdMaxSourceBytes || r.SQL != sql {
			t.Fatal("native exact SQL bytes")
		}
		_, e := file.WriteString(r.SQL)
		return e
	})
	closeErr := file.Close()
	if e != nil || closeErr != nil {
		t.Fatal("bounded native SQL export", e, closeErr)
	}
	execute("CREATE TABLE SQL_BOUND104X(" + strings.Join(defs, ",") + ")")
	execute("INSERT INTO SQL_BOUND104X SELECT * FROM SQL_BOUND104")
	e = s.exportStream(ctx, contract.DataExportRequest{Object: s.Namespace("").Object("table", "SQL_BOUND104X"), SQL: true}, func(contract.DataExportRecord) error {
		t.Fatal("one-byte oversized SQL reached destination")
		return nil
	})
	var sizeFailure *contract.DataExportError
	if !errors.Is(e, errExportSQLLimit) || !errors.As(e, &sizeFailure) || sizeFailure.Reason != "incomplete" {
		t.Fatal("oversized SQL rejection", e)
	}
	ddl := "CREATE TABLE SELECTED104 (ID INTEGER PRIMARY KEY, TXT BLOB SUB_TYPE TEXT CHARACTER SET UTF8)"
	execute(ddl)
	for i := 1; i <= 3; i++ {
		execute(fmt.Sprintf("INSERT INTO SELECTED104 VALUES(%d,CAST('original' AS BLOB SUB_TYPE TEXT))", i))
	}
	p = page("SELECTED104")
	request = contract.DataExportRequest{Object: s.Namespace("").Object("table", "SELECTED104"), Fields: []string{"ID", "TXT"}, Rows: []*contract.RowSnapshot{p.RowSnapshots[2], p.RowSnapshots[0], p.RowSnapshots[1]}}
	captured := request.Clone()
	emitted = 0
	err = s.exportStream(ctx, request, func(r contract.DataExportRecord) error {
		if r.Values[1].Text != "original" {
			t.Fatal("mixed selected snapshots")
		}
		emitted++
		if emitted == 1 {
			execute("UPDATE SELECTED104 SET TXT='concurrent' WHERE ID=2")
			request.Fields[0] = "foreign"
			*request.Rows[1].Fingerprints[0] = strings.Repeat("0", 64)
			request.Rows[2] = nil
		}
		return nil
	})
	if err != nil || emitted != 3 {
		t.Fatal("immutable selected snapshot across commit", err, emitted)
	}
	expectChanged := func(r contract.DataExportRequest) {
		t.Helper()
		emitted := 0
		e := s.exportStream(ctx, r, func(contract.DataExportRecord) error { emitted++; return nil })
		var failure *contract.DataExportError
		if !errors.As(e, &failure) || failure.Reason != "source_changed" || emitted != 0 {
			t.Fatal("changed source accepted", e, emitted)
		}
	}
	// Changing an unselected column must invalidate the whole original observation.
	captured.Fields = []string{"ID"}
	captured.Rows = captured.Rows[2:]
	expectChanged(captured)
	p = page("SELECTED104")
	captured.Rows = p.RowSnapshots[2:]
	execute("DELETE FROM SELECTED104 WHERE ID=3")
	expectChanged(captured)
	p = page("SELECTED104")
	captured.Rows = p.RowSnapshots[:1]
	execute("DROP TABLE SELECTED104")
	execute(ddl)
	execute("INSERT INTO SELECTED104 VALUES(1,'original')")
	expectChanged(captured)
	// Reject empty selections and foreign namespace even when kind discovery is requested.
	for _, r := range []contract.DataExportRequest{{Object: s.Namespace("").Object("table", "EXPORT103"), Rows: []*contract.RowSnapshot{}}, {Object: contract.ObjectRef{ProfileID: s.profileID, Catalog: c.Database, Schema: "foreign", Name: "EXPORT103"}}} {
		if e := s.exportStream(ctx, r, func(contract.DataExportRecord) error { t.Fatal("invalid request emitted"); return nil }); e == nil {
			t.Fatal("invalid original identity accepted")
		}
	}
	// A failing destination must preserve the original read receipt.
	failureErr := errors.New("original destination failed")
	err = s.exportStream(ctx, contract.DataExportRequest{Object: s.Namespace("").Object("table", "EXPORT103"), Rows: page("EXPORT103").RowSnapshots[:1], Fields: []string{"ID"}}, func(contract.DataExportRecord) error { return failureErr })
	var failure *contract.DataExportError
	if !errors.Is(err, failureErr) || !errors.As(err, &failure) || !bytes.Contains([]byte(failure.NativeJSON), []byte("sink_failed")) {
		t.Fatal("selected failure receipt", err)
	}
	f.evidence(t, "selected-export104.json", map[string]any{"selection_order": true, "selected_row_bytes": 16 << 20, "editor_limit_preserved": true, "snapshot_and_request_immutable": true, "changed_deleted_recreated_rejected": true, "sql_requires_independent_replay": true})
}
