package questdb

import (
	"context"
	"errors"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestNativeQuestDBDataWritesAndCAS(t *testing.T) {
	p, password := nativeProfile(t)
	s := nativeSession(t, p, password)
	l := nativeLease(t, s, 901)
	table := nativeTableName()
	nativeSQL(t, l, "CREATE TABLE "+quote(table)+"(id LONG,note STRING)")
	nativeSQL(t, l, "INSERT INTO "+quote(table)+" VALUES(1,'one')")

	runtime := s.DataRuntime()
	object := s.Namespace("qdb").Object("TABLE", table)
	page, err := runtime.AdvancedLoader(context.Background(), p.ID, "qdb", table, contract.DataOptions{Object: object, Limit: 10})
	if err != nil || len(page.Rows) != 1 || len(page.RowSnapshots) != 1 {
		t.Fatalf("initial page: %+v %v", page, err)
	}
	original := page.RowSnapshots[0]
	updated, err := runtime.Saver(context.Background(), p.ID, "qdb", table, []contract.DataEdit{{Kind: "update", Original: original, Values: map[string]contract.DataValue{"note": {Kind: contract.Text, Text: "updated"}}}})
	if err != nil || !updated.CommitConfirmed || updated.Applied != 1 {
		t.Fatalf("update receipt: %+v %v", updated, err)
	}
	if _, err = runtime.Saver(context.Background(), p.ID, "qdb", table, []contract.DataEdit{{Kind: "update", Original: original, Values: map[string]contract.DataValue{"note": {Kind: contract.Text, Text: "stale"}}}}); !errors.Is(err, contract.ErrDataConflict) {
		t.Fatalf("stale update error=%v, want ErrDataConflict", err)
	}

	inserted, err := runtime.Saver(context.Background(), p.ID, "qdb", table, []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{
		"id": {Kind: contract.Integer, Text: "2"}, "note": {Kind: contract.Text, Text: "inserted"},
	}}})
	if err != nil || !inserted.CommitConfirmed || inserted.Applied != 1 {
		t.Fatalf("insert receipt: %+v %v", inserted, err)
	}
	page, err = runtime.AdvancedLoader(context.Background(), p.ID, "qdb", table, contract.DataOptions{Object: object, Limit: 10, SortColumn: "id"})
	if err != nil || len(page.RowSnapshots) != 2 {
		t.Fatalf("page after insert: %+v %v", page, err)
	}
	if deleted, e := runtime.Saver(context.Background(), p.ID, "qdb", table, []contract.DataEdit{{Kind: "delete", Original: page.RowSnapshots[1]}}); !errors.Is(e, contract.ErrUnsupported) || deleted == nil || deleted.Applied != 0 {
		t.Fatalf("delete changed unsupported behavior: %+v %v", deleted, e)
	}

	badBatch, err := runtime.Saver(context.Background(), p.ID, "qdb", table, []contract.DataEdit{
		{Kind: "insert", Values: map[string]contract.DataValue{"id": {Kind: contract.Integer, Text: "3"}, "note": {Kind: contract.Text, Text: "rolled back"}}},
		{Kind: "update", Values: map[string]contract.DataValue{"note": {Kind: contract.Text, Text: "invalid"}}},
	})
	if !errors.Is(err, contract.ErrUnsupported) || badBatch != nil {
		t.Fatalf("invalid batch was acknowledged: %+v %v", badBatch, err)
	}
	if count, e := s.count(context.Background(), p.ID, "qdb", table); e != nil || count != 2 {
		t.Fatalf("failed batch was not rolled back: count=%d err=%v", count, e)
	}

	readOnly := p
	readOnly.ID++
	readOnly.QuestDBOptions.ReadOnly = true
	ro, err := OpenSession(context.Background(), readOnly, password)
	if err != nil {
		t.Fatal(err)
	}
	roRuntime := ro.(*Session).DataRuntime()
	if _, err := roRuntime.Saver(context.Background(), readOnly.ID, "qdb", table, []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"id": {Kind: contract.Integer, Text: "4"}, "note": {Kind: contract.Text, Text: "blocked"}}}}); !errors.Is(err, contract.ErrUnsupported) {
		t.Fatalf("read-only write error=%v, want ErrUnsupported", err)
	}
	_ = ro.Close()
}
