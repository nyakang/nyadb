package schemaagent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func verifyEdits(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	r := contract.ComposeData(s)
	if r.Saver == nil || !r.NativeReceipts {
		t.Fatal("no data saver")
	}
	run := func(sql string) {
		t.Helper()
		if _, err := q.Execute(ctx, n.Schema, sql); err != nil {
			t.Fatal("fixture statement", sql, err)
		}
	}
	name := fmt.Sprintf("NYA%d", time.Now().UnixNano())
	table := n.Schema + "." + name
	flagType, flag := "INTEGER", "1"
	if s.desc.Kind == connections.Xugu {
		flagType, flag = "BOOLEAN", "true"
	}
	ddl := "CREATE TABLE " + table + " (ID INTEGER PRIMARY KEY,LABEL VARCHAR(120),PRICE DECIMAL(12,2),ENABLED " + flagType + ")"
	run(ddl)
	defer run("DROP TABLE " + table)
	load := func() *contract.DataPage {
		t.Helper()
		page, err := r.AdvancedLoader(ctx, n.ProfileID, n.Schema, name, contract.DataOptions{Object: n.Object("table", name), Limit: 10})
		if err != nil || page.Editable == nil || !*page.Editable || contract.DataColumnEditAllowed(page, "ID", "update") {
			t.Fatal("edit scope", err)
		}
		return page
	}
	save := func(edits ...contract.DataEdit) {
		t.Helper()
		result, err := r.Saver(ctx, n.ProfileID, n.Schema, name, edits)
		if err != nil || result.Applied != len(edits) || !result.CommitConfirmed || result.CommitUncertain || result.NativeJSON == "" || len(result.Outcomes) != len(edits) {
			t.Fatal("save", err)
		}
	}
	insert := contract.DataEdit{Kind: "insert", Values: map[string]contract.DataValue{"ID": {Text: "1"}, "LABEL": {Text: "原始 'A';test"}, "PRICE": {Text: "12.34"}, "ENABLED": {Text: flag}}}
	second := contract.DataEdit{Kind: "insert", Values: map[string]contract.DataValue{"ID": {Text: "2"}, "LABEL": {Null: true, Kind: contract.Null}}}
	save(insert, second)
	first := load()
	if len(first.Rows) != 2 || first.RowSnapshots[0] == nil || first.Rows[0][1].Value.Text != "原始 'A';test" || first.Rows[0][2].Value.Text != "12.34" || !first.Rows[1][1].Null {
		t.Fatal("insert values")
	}
	update := contract.DataEdit{Kind: "update", Original: first.RowSnapshots[0], Values: map[string]contract.DataValue{"LABEL": {Text: "Edited"}, "PRICE": {Text: "-2.43"}}}
	remove := contract.DataEdit{Kind: "delete", Original: first.RowSnapshots[1]}
	run("UPDATE " + table + " SET LABEL='原始 ''a'';test ' WHERE ID=1")
	result, err := r.Saver(ctx, n.ProfileID, n.Schema, name, []contract.DataEdit{remove, update})
	if !errors.Is(err, contract.ErrDataConflict) || result.Applied != 0 || result.CommitConfirmed || result.CommitUncertain || result.NativeJSON == "" {
		t.Fatal("stale rollback", err)
	}
	after := load()
	external := "原始 'a';test "
	invalidText := ""
	if s.desc.Kind == connections.Oscar {
		invalidText = "bad\x00text"
	}
	if s.desc.Kind == connections.Xugu {
		external = strings.TrimSuffix(external, " ")
		invalidText = "trailing "
	}
	if len(after.Rows) != 2 || after.Rows[0][1].Value.Text != external {
		t.Fatal("external change or first delete not rolled back")
	}
	update.Original = after.RowSnapshots[0]
	save(update, remove)
	changed := load()
	if len(changed.Rows) != 1 || changed.Rows[0][1].Value.Text != "Edited" || changed.Rows[0][2].Value.Text != "-2.43" {
		t.Fatal("update/delete")
	}
	if s.desc.Kind == connections.Oscar {
		for _, v := range []string{"", "中文 'a'  ", "Edited"} {
			save(contract.DataEdit{Kind: "update", Original: changed.RowSnapshots[0], Values: map[string]contract.DataValue{"LABEL": {Text: v}}})
			changed = load()
			if len(changed.Rows) != 1 || changed.Rows[0][1].Null || changed.Rows[0][1].Value.Text != v {
				t.Fatal("OSCAR VARCHAR round trip")
			}
		}
	}
	for _, bad := range []map[string]contract.DataValue{
		{"LABEL": {Text: invalidText}}, {"ID": {Text: "9"}}, {"PRICE": {Text: "3.456"}}, {"LABEL": {Text: strings.Repeat("字", 121)}},
	} {
		if _, err := r.Saver(ctx, n.ProfileID, n.Schema, name, []contract.DataEdit{{Kind: "update", Values: bad, Original: changed.RowSnapshots[0]}}); err == nil {
			t.Fatal("invalid change accepted")
		}
	}
	run("DROP TABLE " + table)
	run(ddl)
	save(contract.DataEdit{Kind: "insert", Values: map[string]contract.DataValue{"ID": {Text: "1"}, "LABEL": {Text: "Edited"}, "PRICE": {Text: "-2.43"}, "ENABLED": {Text: flag}}})
	if _, err := r.Saver(ctx, n.ProfileID, n.Schema, name, []contract.DataEdit{{Kind: "delete", Original: changed.RowSnapshots[0]}}); err == nil {
		t.Fatal("stale snapshot deleted recreated row")
	}
	if len(load().Rows) != 1 {
		t.Fatal("recreated table lost data")
	}
	// An agent error during a batch is not a commit receipt. A server
	// read checks rollback separately from what the adapter can prove.
	dup, err := r.Saver(ctx, n.ProfileID, n.Schema, name, []contract.DataEdit{second, insert})
	if err == nil || dup.CommitConfirmed || dup.NativeJSON == "" || len(load().Rows) != 1 {
		t.Fatal("duplicate key left partial data", err)
	}
	if s.desc.Kind == connections.Xugu && (!dup.CommitUncertain || !errors.Is(err, contract.ErrDataCommitUncertain)) {
		t.Fatal("missing Xugu rollback receipt treated as proof")
	}
	if s.desc.Kind != connections.Xugu && (dup.CommitUncertain || dup.Applied != 0) {
		t.Fatal("acknowledged JDBC rollback lost")
	}
	if _, err := r.Saver(ctx, n.ProfileID, n.Schema, "GRID_VIEW", []contract.DataEdit{insert}); !errors.Is(err, contract.ErrDataReadOnly) {
		t.Fatal("view write", err)
	}

	identity := "INTEGER GENERATED ALWAYS AS IDENTITY PRIMARY KEY"
	if s.desc.Kind == connections.Oscar {
		identity = "SERIAL PRIMARY KEY"
	}
	if s.desc.Kind == connections.Xugu {
		identity = "INTEGER IDENTITY(1,1) PRIMARY KEY"
	}
	for _, column := range []string{"INTEGER", identity} {
		run("DROP TABLE " + table)
		run("CREATE TABLE " + table + " (ID " + column + ",LABEL VARCHAR(120))")
		page, err := r.AdvancedLoader(ctx, n.ProfileID, n.Schema, name, contract.DataOptions{Object: n.Object("table", name), Limit: 5})
		if err != nil || page.Editable == nil || *page.Editable || len(page.ColumnMetadata) != 2 || page.ColumnMetadata[0].Generated != (column == identity) {
			t.Fatal("identity or unkeyed table scope", column, err)
		}
		if _, err := r.Saver(ctx, n.ProfileID, n.Schema, name, []contract.DataEdit{insert}); !errors.Is(err, contract.ErrDataReadOnly) {
			t.Fatal("read-only save", err)
		}
	}
}
