package engines

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestExasolRealSQLMetadataPagingAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_EXASOL_IT") != "1" {
		t.Skip("requires explicit disposable Exasol database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	p, _ := connections.Defaults(connections.Exasol)
	p.ID, p.Name, p.Host, p.Port, p.Database, p.Username = 11006, "Exasol integration", "127.0.0.1", 8563, "DB1", "sys"
	p.TLSMode = "require"
	raw, err := OpenSession(ctx, p, "exasol")
	if err != nil {
		t.Fatal(err)
	}
	q, err := raw.(contract.QueryProvider).ReserveQuery(uint64(p.ID))
	if err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if _, err = q.Execute(ctx, "SYS", "CREATE SCHEMA IF NOT EXISTS NYADB_IT"); err != nil {
		q.Release()
		raw.Close()
		t.Fatal(err)
	}
	if _, err = q.Execute(ctx, "NYADB_IT", "DROP TABLE IF EXISTS NYADB_EXASOL_IT"); err != nil {
		q.Release()
		raw.Close()
		t.Fatal(err)
	}
	if _, err = q.Execute(ctx, "NYADB_IT", "CREATE TABLE NYADB_EXASOL_IT (id DECIMAL(18,0) IDENTITY, name VARCHAR(80))"); err != nil {
		q.Release()
		raw.Close()
		t.Fatal(err)
	}
	if _, err = q.Execute(ctx, "NYADB_IT", "INSERT INTO NYADB_EXASOL_IT (name) VALUES ('exa')"); err != nil {
		q.Release()
		raw.Close()
		t.Fatal(err)
	}
	result, err := q.Execute(ctx, "NYADB_IT", "SELECT name FROM NYADB_EXASOL_IT")
	if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][0].Text != "exa" {
		t.Fatalf("Exasol query result=%+v err=%v", result, err)
	}
	q.Release()
	meta := raw.(contract.MetadataProvider)
	namespaces, err := meta.Namespaces(ctx)
	if err != nil || len(namespaces) == 0 {
		raw.Close()
		t.Fatalf("Exasol namespaces=%+v err=%v", namespaces, err)
	}
	objects, err := meta.Browse(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "NYADB_IT"})
	if err != nil {
		raw.Close()
		t.Fatal(err)
	}
	found := false
	for _, object := range objects {
		if strings.EqualFold(object.Ref.Name, "NYADB_EXASOL_IT") {
			found = true
		}
	}
	if !found {
		raw.Close()
		t.Fatalf("Exasol table missing from metadata: %+v", objects)
	}
	structure, err := meta.TableMetadata(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "NYADB_IT"}.Object("table", "NYADB_EXASOL_IT"))
	if err != nil || len(structure.Columns) != 2 || structure.Columns[0].Key == "" || !structure.Editable {
		raw.Close()
		t.Fatalf("Exasol structure=%+v err=%v", structure, err)
	}
	page, err := raw.(*Session).Page(ctx, contract.PageRequest{Object: contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "NYADB_IT"}.Object("table", "NYADB_EXASOL_IT"), Limit: 10})
	if err != nil || len(page.Rows) != 1 || page.Rows[0][1].Text != "exa" {
		raw.Close()
		t.Fatalf("Exasol page=%+v err=%v", page, err)
	}
	tx, err := raw.(*Session).Begin(ctx)
	if err != nil {
		raw.Close()
		t.Fatal("Exasol edit begin failed: ", err)
	}
	edit := contract.Edit{Kind: "update", Identity: page.Identities[0], Original: page.Rows[0], Values: map[string]contract.Cell{"NAME": {Kind: contract.Text, Text: "exa-updated"}}}
	if result, applyErr := tx.Apply(ctx, page.Table.Object, []contract.Edit{edit}); applyErr != nil || result.Applied != 1 {
		tx.Close()
		raw.Close()
		t.Fatalf("Exasol edit apply result=%+v err=%v", result, applyErr)
	}
	if result, commitErr := tx.Commit(ctx); commitErr != nil || !result.CommitConfirmed || !result.Verified {
		raw.Close()
		t.Fatalf("Exasol edit commit result=%+v err=%v", result, commitErr)
	}
	updated, err := raw.(*Session).Page(ctx, contract.PageRequest{Object: page.Table.Object, Limit: 10})
	if err != nil || len(updated.Rows) != 1 || updated.Rows[0][1].Text != "exa-updated" {
		raw.Close()
		t.Fatalf("Exasol updated page=%+v err=%v", updated, err)
	}
	insertTx, err := raw.(*Session).Begin(ctx)
	if err != nil {
		raw.Close()
		t.Fatal("Exasol insert begin failed: ", err)
	}
	insert := contract.Edit{Kind: "insert", Values: map[string]contract.Cell{
		"ID":   {Kind: contract.Integer, Text: "2"},
		"NAME": {Kind: contract.Text, Text: "inserted"},
	}}
	if result, insertErr := insertTx.Apply(ctx, page.Table.Object, []contract.Edit{insert}); insertErr != nil || result.Applied != 1 {
		insertTx.Close()
		raw.Close()
		t.Fatalf("Exasol insert apply result=%+v err=%v", result, insertErr)
	}
	if result, commitErr := insertTx.Commit(ctx); commitErr != nil || !result.CommitConfirmed || !result.Verified {
		raw.Close()
		t.Fatalf("Exasol insert commit result=%+v err=%v", result, commitErr)
	}
	inserted, err := raw.(*Session).Page(ctx, contract.PageRequest{Object: page.Table.Object, Limit: 10})
	if err != nil || len(inserted.Rows) != 2 {
		raw.Close()
		t.Fatalf("Exasol inserted page=%+v err=%v", inserted, err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	recovered, err := OpenSession(ctx, p, "exasol")
	if err != nil {
		t.Fatal("explicit recovery failed: ", err)
	}
	defer recovered.Close()
}
