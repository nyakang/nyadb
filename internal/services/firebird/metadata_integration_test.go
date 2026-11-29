package firebird

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestFirebirdNativeStructureSnapshotBinaryAndNativeKeys(t *testing.T) {
	f, store, c := fixture(t)
	var mu sync.Mutex
	var receipts []map[string]any
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		f.evidence(t, "metadata100-receipts.json", receipts)
	})
	s, err := (Provider{Store: store, Started: f.started, Observe: func(method string, r agentbridge.Receipt) {
		mu.Lock()
		defer mu.Unlock()
		receipts = append(receipts, map[string]any{"method": method, "receipt": r, "original": json.RawMessage(r.OriginalResponse())})
		if r.RemoteError != nil {
			t.Logf("%s: %s", method, r.OriginalResponse())
		}
	}}).OpenManaged(context.Background(), 10001, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q, err := s.ReserveQuery(100)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	o := s.Namespace("").Object("table", " Child%100")
	structure, err := s.TableMetadata(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	columns := map[string]contract.StructureColumn{}
	for _, col := range structure.Columns {
		columns[col.Name] = col
	}
	if len(columns) != 9 || structure.Editable || structure.Comment != "复合结构 猫" {
		t.Fatal("native structure identity", structure)
	}
	if id := columns["id"]; !id.Generated || id.Key != "PRI" || id.ValueKind != contract.Integer || !strings.Contains(id.Extra, "GENERATED ALWAYS AS IDENTITY") {
		t.Fatal("identity column", id)
	}
	if col := columns["domain"]; col.Nullable || col.Default == nil || *col.Default != "7" || !strings.Contains(col.Extra, `domain " Count100"`) || !strings.Contains(col.Extra, "CHECK (VALUE>=0)") {
		t.Fatal("domain metadata", col)
	}
	if col := columns["label"]; col.ValueKind != contract.Text || col.CharacterMaxLength == nil || *col.CharacterMaxLength != 24 || col.CharacterSet == nil || *col.CharacterSet != "UTF8" || col.Collation == nil || *col.Collation != "UNICODE_CI_AI" || col.Comment != "字段 备注" {
		t.Fatal("text charset metadata", col)
	}
	if col := columns["raw"]; col.ValueKind != contract.Binary || col.DataType != "VARBINARY" || col.CharacterMaxLength == nil || *col.CharacterMaxLength != 8 {
		t.Fatal("OCTETS alias", col)
	}
	if col := columns["price"]; col.ValueKind != contract.Decimal || col.NumericPrecision == nil || *col.NumericPrecision != 38 || col.NumericScale == nil || *col.NumericScale != 8 {
		t.Fatal("exact decimal metadata", col)
	}
	if col := columns["computed"]; !col.Generated || !strings.Contains(col.Extra, `("pA"+"pB")`) {
		t.Fatal("computed metadata", col)
	}
	if col := columns["array"]; col.ValueKind != "" || col.DataType != "ARRAY" {
		t.Fatal("array was guessed as a scalar", col)
	}
	indexes := map[string]contract.StructureIndex{}
	primary := false
	for _, index := range structure.Indexes {
		indexes[index.Name] = index
		if index.Type == "PRIMARY KEY" && index.Unique && len(index.Columns) == 1 && index.Columns[0].Name == "id" {
			primary = true
		}
	}
	if !primary {
		t.Fatal("generated primary index name lost primary identity")
	}
	if index := indexes["Desc100"]; len(index.Columns) != 2 || index.Columns[0].Name != "label" || index.Columns[1].Name != "pA" || index.Columns[0].Direction != "DESC" || index.Columns[1].Direction != "DESC" {
		t.Fatal("ordered descending index", index)
	}
	if index := indexes["Expr100"]; !strings.Contains(index.Type, "EXPRESSION") || len(index.Columns) != 0 {
		t.Fatal("expression index guessed as field", index)
	}
	if index := indexes["Partial100"]; !strings.Contains(index.Type, "PARTIAL") || !strings.Contains(index.Type, "INACTIVE") {
		t.Fatal("partial inactive index", index)
	}
	if index := indexes["Nullable100"]; !index.Unique || len(index.Columns) != 1 || !columns[index.Columns[0].Name].Nullable {
		t.Fatal("nullable unique identity", index)
	}
	if len(structure.ForeignKeys) != 1 {
		t.Fatal("foreign key grouping", structure.ForeignKeys)
	}
	fk := structure.ForeignKeys[0]
	if fk.Name != "FK Pair100" || fk.ReferencedDatabase != c.Database || fk.ReferencedTable != " Parent_100" || fk.OnUpdate != "CASCADE" || fk.OnDelete != "SET NULL" || len(fk.Columns) != 2 || fk.Columns[0].Name != "pB" || fk.Columns[0].ReferencedName != "B" || fk.Columns[1].Name != "pA" || fk.Columns[1].ReferencedName != "A" {
		t.Fatal("ordered foreign key", fk)
	}
	definitions := map[string]string{}
	for _, d := range structure.Definitions {
		key := d.Kind + "\x00" + d.Name
		if _, exists := definitions[key]; exists {
			t.Fatal("duplicate source kind and identity", key)
		}
		definitions[key] = d.SQL
	}
	if definitions["index expression\x00Expr100"] != `(UPPER("label"))` || definitions["index predicate\x00Partial100"] != `WHERE "price">0` {
		t.Fatal("original native index sources", definitions)
	}
	if !strings.Contains(definitions["INDEX DDL\x00Expr100"], `COMPUTED BY (UPPER("label"))`) || !strings.Contains(definitions["INDEX DDL\x00Partial100"], `ALTER INDEX "Partial100" INACTIVE`) {
		t.Fatal("complete index creation lost original semantics")
	}
	parent, err := s.TableMetadata(context.Background(), s.Namespace("").Object("table", " Parent_100"))
	if err != nil {
		t.Fatal(err)
	}
	parentKey := false
	for _, i := range parent.Indexes {
		if i.Type == "PRIMARY KEY" && len(i.Columns) == 2 && i.Columns[0].Name == "B" && i.Columns[1].Name == "A" {
			parentKey = true
		}
	}
	if !parentKey {
		t.Fatal("composite primary order", parent.Indexes)
	}
	attachment, err := q.Execute(context.Background(), c.Database, `SELECT CURRENT_CONNECTION FROM RDB$DATABASE`)
	if err != nil {
		t.Fatal(err)
	}
	attachmentID := attachment.Sets[0].Rows[0][0].Text
	result, err := q.Execute(context.Background(), c.Database, `SELECT "raw",CAST(X'00FF80' AS BINARY(5)), '0x00ff80' FROM " Child%100"`)
	if err != nil {
		t.Fatal(err)
	}
	row := result.Sets[0].Rows[0]
	if row[0].Kind != contract.Binary || !bytes.Equal(row[0].Bytes, []byte{0, 255, 128}) || row[1].Kind != contract.Binary || !bytes.Equal(row[1].Bytes, []byte{0, 255, 128, 0, 0}) || row[2].Kind != contract.Text || row[2].Text != "0x00ff80" {
		t.Fatal("JDBC binary code lost to VARCHAR alias", row)
	}
	if _, err = q.Execute(context.Background(), c.Database, `SELECT "array" FROM " Child%100"`); err == nil {
		t.Fatal("unsupported array admitted")
	}
	attachment, err = q.Execute(context.Background(), c.Database, `SELECT CURRENT_CONNECTION FROM RDB$DATABASE`)
	if err != nil {
		t.Fatal("array error poisoned attachment", err)
	}
	if attachment.Sets[0].Rows[0][0].Text != attachmentID {
		t.Fatal("array error silently replaced original attachment")
	}
	if _, err = s.TableMetadata(context.Background(), s.Namespace("").Object("table", "child%100")); !errors.Is(err, connections.ErrNotFound) {
		t.Fatal("case alias admitted", err)
	}
	if _, err = s.TableMetadata(context.Background(), s.Namespace("").Object("view", o.Name)); !errors.Is(err, connections.ErrNotFound) {
		t.Fatal("table/view mismatch admitted", err)
	}
	view, err := s.TableMetadata(context.Background(), s.Namespace("").Object("view", "View100"))
	if err != nil || view.Editable || len(view.Columns) != 3 {
		t.Fatal("read-only view metadata", view, err)
	}

	original := openNative(t, s.process, true)
	wrongOwner := &ManagedSession{owner: &ManagedProcess{}}
	wrongProfile := o
	wrongProfile.ProfileID++
	for _, candidate := range []*ManagedSession{nil, wrongOwner} {
		if _, err = s.structure(context.Background(), candidate, o); !errors.Is(err, connections.ErrInvalid) {
			t.Fatal("unowned attachment admitted", err)
		}
	}
	if _, err = s.structure(context.Background(), original, wrongProfile); !errors.Is(err, connections.ErrInvalid) {
		t.Fatal("foreign profile admitted", err)
	}
	before, err := s.structure(context.Background(), original, o)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = q.Execute(context.Background(), c.Database, `ALTER TABLE " Child%100" ADD "late100" INTEGER`); err != nil {
		t.Fatal(err)
	}
	after, err := s.structure(context.Background(), original, o)
	if err != nil || len(before.Columns) != 9 || len(after.Columns) != 9 {
		t.Fatal("mixed schema snapshot", before, after, err)
	}
	write, err := original.Call(context.Background(), "execute_query", map[string]any{"sql": `UPDATE " Child%100" SET "price"=2`, "maxRows": 1})
	if err == nil || write.RemoteError == nil || write.RemoteError.SQLState != "25006" || !write.ExecutorAcknowledged {
		t.Fatal("metadata snapshot write", write, err)
	}
	if _, err = original.Close(); err != nil {
		t.Fatal(err)
	}
	fresh, err := s.TableMetadata(context.Background(), o)
	if err != nil || len(fresh.Columns) != 10 {
		t.Fatal("new metadata snapshot did not see schema change", fresh, err)
	}
	if _, err = q.Execute(context.Background(), c.Database, `ALTER TABLE " Child%100" DROP "late100"`); err != nil {
		t.Fatal(err)
	}
	for range 8 {
		fresh, err = s.TableMetadata(context.Background(), o)
		if err != nil || len(fresh.Columns) != 9 {
			t.Fatal("metadata close/reopen state", err)
		}
	}
	f.evidence(t, "metadata100.json", map[string]any{"structure": structure, "parent": parent, "view": view, "snapshot_before_columns": len(before.Columns), "snapshot_after_concurrent_ddl_columns": len(after.Columns), "fresh_snapshot_saw_added_column": true, "metadata_write_rejection": write, "binary_alias_exact": true, "unsupported_array_rejected": true, "array_error_preserved_attachment": attachmentID, "original_owner_enforced": true, "metadata_reopen_cycles": 8})
}
