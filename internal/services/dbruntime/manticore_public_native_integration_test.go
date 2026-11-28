package dbruntime

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/schemaddl"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
)

func TestManticoreNativePublicRuntimeDocumentsAndGenerations(t *testing.T) {
	f := manticorefixture.Read(t)
	p := f.Profile(t, 9201)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	m := New()
	RegisterBuiltins(m, nil)
	defer m.Close()
	first, err := m.ConnectSession(ctx, p, f.Secret())
	if err != nil {
		t.Fatal(err)
	}
	session, err := m.ConnectSession(ctx, p, f.Secret())
	if err != nil || session.Generation() <= first.Generation() {
		t.Fatal("public generation", err)
	}
	caps := session.Capabilities()
	if !caps.Query || !caps.Metadata || !caps.EditableTables || !caps.FieldChunks || !caps.Export || !caps.Count || !caps.JSONL || !caps.DesignTables || !caps.Objects || caps.Transactions || caps.Accounts || caps.Import || caps.Explain || m.Administration(p.ID) != nil {
		t.Fatal("public feature boundary", caps)
	}
	ns := m.Namespace(p.ID, "Manticore")
	if ns.ProfileID != p.ID || ns.Catalog != "Manticore" || ns.Schema != "" || m.Namespace(p.ID, "") != ns {
		t.Fatal("public native namespace", ns)
	}
	query := session.(contract.QueryProvider)
	q, err := query.ReserveQuery(9201)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	run := func(sql string) contract.SQLResult {
		t.Helper()
		out, err := q.Execute(ctx, "Manticore", sql)
		if err != nil {
			t.Fatal("original SQL", err)
		}
		return out
	}
	table := fmt.Sprintf("nyadb_public92_%d", time.Now().UnixNano())
	run("CREATE TABLE " + table + " (title text,qty integer,tag string,metadata json)")
	meta := session.(contract.MetadataProvider)
	objects, err := meta.Browse(ctx, ns)
	if err != nil {
		t.Fatal(err)
	}
	object := ns.Object("table", table)
	found := false
	for _, o := range objects {
		if o.Ref == object && o.Engine == "rt" {
			found = true
		}
	}
	if !found {
		t.Fatal("native table identity not published")
	}
	base := contract.ComposeData(session)
	if base.ReserveDocument == nil || base.Transactions.Begin != nil {
		t.Fatal("document feature missing or fabricated transaction")
	}
	d, err := base.ReserveDocument(object)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	r := d.Runtime()
	long := strings.Repeat("猫", 2049)
	edits := []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"id": {Kind: contract.Integer, Text: "1"}, "title": {Kind: contract.Text, Text: long}, "qty": {Kind: contract.Integer, Text: "8"}, "metadata": {Kind: contract.JSON, Text: `{"x":1}`}}}}
	plan, err := r.PreviewEdits(ctx, p.ID, ns.Catalog, table, edits)
	if err != nil {
		t.Fatal("public immutable preview", err)
	}
	edits[0].Values["title"] = contract.DataValue{Text: "caller changed"}
	write, err := r.SubmitEdits(ctx, p.ID, ns.Catalog, table, plan)
	if err != nil || !contract.DataWriteComplete(write, 1) || write.CommitConfirmed {
		t.Fatal("native independent receipt", write, err)
	}
	if _, err = r.SubmitEdits(ctx, p.ID, ns.Catalog, table, plan); err == nil {
		t.Fatal("consumed public plan replayed")
	}
	plan.Close()
	page, err := r.AdvancedLoader(ctx, p.ID, ns.Catalog, table, contract.DataOptions{Object: object, Limit: 10})
	if err != nil || page.Object != object || len(page.Rows) != 1 || page.RowRefs[0].Object != object || page.Rows[0][1].Text != strings.Repeat("猫", 1024) {
		t.Fatal("public page identity/typed value", page, err)
	}
	chunk, err := r.Chunk(ctx, p.ID, ns.Catalog, table, "title", *page.RowRefs[0], 1024, 1024)
	if err != nil || chunk.Text != strings.Repeat("猫", 1024) || chunk.TotalUnits != 2049 {
		t.Fatal("original field", chunk, err)
	}
	var exported []string
	err = r.Exporter(ctx, p.ID, ns.Catalog, table, contract.DataOptions{Object: object}, []string{"title"}, func(row []contract.DataValue) error { exported = append(exported, row[0].Text); return nil })
	if err != nil || !reflect.DeepEqual(exported, []string{long}) {
		t.Fatal("complete export", err)
	}
	// Public row identities retain the native full-row observation and permits.
	row, err := r.RowReader(ctx, p.ID, ns.Catalog, table, *page.RowRefs[0])
	if err != nil || row.Snapshot == nil {
		t.Fatal("complete original row", err)
	}
	mutate := func(edit contract.DataEdit) *contract.DataEditResult {
		t.Helper()
		plan, err := r.PreviewEdits(ctx, p.ID, ns.Catalog, table, []contract.DataEdit{edit})
		if err != nil {
			t.Fatal("public native edit preview", err)
		}
		defer plan.Close()
		out, err := r.SubmitEdits(ctx, p.ID, ns.Catalog, table, plan)
		if err != nil || !contract.DataWriteComplete(out, 1) || out.CommitConfirmed {
			t.Fatal("public native edit receipt", out, err)
		}
		return out
	}
	updated := mutate(contract.DataEdit{Kind: "update", Original: row.Snapshot, Values: map[string]contract.DataValue{"qty": {Kind: contract.Integer, Text: "9"}}})
	page, err = r.AdvancedLoader(ctx, p.ID, ns.Catalog, table, contract.DataOptions{Object: object, Limit: 10})
	if err != nil || page.Rows[0][2].Text != "9" {
		t.Fatal("public update did not reach original row", err)
	}
	row, err = r.RowReader(ctx, p.ID, ns.Catalog, table, *page.RowRefs[0])
	if err != nil {
		t.Fatal(err)
	}
	row.Values["title"] = contract.DataValue{Kind: contract.Text, Text: "replaced original"}
	replaced := mutate(contract.DataEdit{Kind: "replace", Original: row.Snapshot, Values: row.Values})
	page, err = r.AdvancedLoader(ctx, p.ID, ns.Catalog, table, contract.DataOptions{Object: object, Limit: 10})
	if err != nil || page.Rows[0][1].Text != "replaced original" || page.Rows[0][2].Text != "9" {
		t.Fatal("public replacement lost other original values", err)
	}
	deleted := mutate(contract.DataEdit{Kind: "delete", Original: page.RowSnapshots[0]})
	if len(run("SELECT id FROM "+table).Rows) != 0 {
		t.Fatal("public delete did not reach native table")
	}
	mutate(contract.DataEdit{Kind: "insert", Values: map[string]contract.DataValue{"id": {Kind: contract.Integer, Text: "2"}, "qty": {Kind: contract.Integer, Text: "10"}}})
	request := contract.SchemaDesignDocumentRequest{DocumentID: "public-schema92", Target: contract.SchemaDesignTarget{Object: object, Generation: session.Generation()}}
	schema, err := session.(contract.SchemaDesignDocumentsProvider).ReserveSchemaDesignDocument(request)
	if err != nil {
		t.Fatal("public schema owner", err)
	}
	defer schema.Close()
	ops := schema.Operations()
	original, err := ops.Snapshot(ctx, request.Target)
	if err != nil || original.Target != request.Target || !original.Schema.Exists || !ops.CanApply(request.Target) {
		t.Fatal("schema generation translation", original, err)
	}
	desired := original.Schema.Table.Clone()
	desired.Clauses = append(desired.Clauses, schemaddl.Clause{ID: "new:added", Kind: "column", Name: "added", SQL: "integer"})
	changed := ops.Apply(ctx, contract.SchemaDesignRequest{Original: original, Desired: desired})
	if changed.Error != nil || !changed.Verified || changed.State != "committed" || changed.Actual.Target != request.Target || changed.Receipt.Original.Target != request.Target {
		t.Fatal("public original schema receipt", changed)
	}
	truncated := ops.Truncate(ctx, *changed.Actual)
	if truncated.Error != nil || !truncated.Verified || truncated.Receipt.Original.Target != request.Target || truncated.Receipt.Operation != "truncate" {
		t.Fatal("public truncate receipt", truncated)
	}
	actual := run("SELECT id FROM " + table)
	if len(actual.Rows) != 0 {
		t.Fatal("truncate did not reach native table")
	}
	createTarget := contract.SchemaDesignTarget{Object: ns.Object("table", table+"_created"), Generation: session.Generation()}
	createDoc, err := session.(contract.SchemaDesignDocumentsProvider).ReserveSchemaDesignDocument(contract.SchemaDesignDocumentRequest{DocumentID: "public-create92", Target: createTarget})
	if err != nil {
		t.Fatal(err)
	}
	defer createDoc.Close()
	createOps := createDoc.Operations()
	absent, err := createOps.Snapshot(ctx, createTarget)
	if err != nil || absent.Schema.Exists {
		t.Fatal("public original absence", err)
	}
	createRequest := contract.SchemaDesignRequest{Original: absent, Desired: schemaddl.Table{Name: createTarget.Object.Name, Clauses: []schemaddl.Clause{{ID: "native:id", Kind: "column", Name: "id", SQL: "bigint"}, {ID: "new:title", Kind: "column", Name: "title", SQL: "text"}}}}
	created := createOps.Apply(ctx, createRequest)
	if created.Error != nil || !created.Verified || created.Actual.Target != createTarget || created.Receipt.Original.Target != createTarget || created.Receipt.Original.Schema.Exists {
		t.Fatal("public create original receipt", created)
	}
	if replay := createOps.Apply(ctx, createRequest); replay.Error == nil {
		t.Fatal("public absence proof replayed")
	}
	dropSnapshot, err := createOps.Snapshot(ctx, createTarget)
	if err != nil {
		t.Fatal(err)
	}
	dropped := createOps.Drop(ctx, dropSnapshot)
	if dropped.Error != nil || !dropped.Verified || dropped.Receipt.Original.Target != createTarget || dropped.Actual.Schema.Exists {
		t.Fatal("public drop original receipt", dropped)
	}
	replacement, err := m.ConnectSession(ctx, p, f.Secret())
	if err != nil || replacement.Generation() <= session.Generation() {
		t.Fatal("explicit replacement", err)
	}
	if _, err = q.Execute(ctx, ns.Catalog, "SELECT 99"); !errors.Is(err, contract.ErrRevoked) {
		t.Fatal("old query reached replacement", err)
	}
	if _, err = r.Loader(ctx, p.ID, ns.Catalog, table, 0, 10); !errors.Is(err, contract.ErrRevoked) {
		t.Fatal("old data reached replacement", err)
	}
	if _, err = ops.Snapshot(ctx, request.Target); !errors.Is(err, contract.ErrRevoked) {
		t.Fatal("old schema reached replacement", err)
	}
	session.Close()
	if !m.IsConnected(p.ID) {
		t.Fatal("old close revoked replacement")
	}
	q2, err := replacement.(contract.QueryProvider).ReserveQuery(9202)
	if err != nil {
		t.Fatal(err)
	}
	defer q2.Release()
	if _, err = q2.Execute(ctx, ns.Catalog, "DROP TABLE "+table); err != nil {
		t.Fatal(err)
	}
	f.Evidence(t, "public-runtime-documents.json", map[string]any{"generation": session.Generation(), "replacement_generation": replacement.Generation(), "object": object, "capabilities": caps, "write": write, "update": updated, "replace": replaced, "delete": deleted, "page": page, "chunk": chunk, "schema": changed, "truncate": truncated, "create": created, "drop": dropped, "old_bindings_revoked": true, "version": f.Version})
}
