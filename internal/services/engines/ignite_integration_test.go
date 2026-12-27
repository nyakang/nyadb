package engines

import (
	"context"
	"net"
	"os"
	"testing"
	"time"

	ignite "github.com/amsokol/ignite-go-client/binary/v1"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestIgniteV2RealSQLMetadataAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_IGNITE_IT") != "1" {
		t.Skip("requires explicit disposable Apache Ignite 2 broker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, err := ignite.Connect(ignite.ConnInfo{Network: "tcp", Host: "127.0.0.1", Port: 10800, Major: 1, Minor: 1, Patch: 0, Dialer: net.Dialer{Timeout: 10 * time.Second}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.CacheCreateWithName("PUBLIC"); err != nil {
		t.Logf("cache already exists: %v", err)
	}
	p, _ := connections.Defaults(connections.Ignite)
	p.ID, p.Name, p.Host, p.Port = 11001, "Ignite integration", "127.0.0.1", 10800
	raw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	q, err := raw.(contract.QueryProvider).ReserveQuery(11001)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	table := "NYADB_IGNITE_IT"
	if _, err = q.Execute(ctx, "PUBLIC", "DROP TABLE IF EXISTS "+table+"; CREATE TABLE "+table+" (ID INT PRIMARY KEY, NAME VARCHAR)"); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Execute(ctx, "PUBLIC", "INSERT INTO "+table+" (ID, NAME) VALUES (1, 'ignite')"); err != nil {
		t.Fatal(err)
	}
	result, err := q.Execute(ctx, "PUBLIC", "SELECT ID, NAME FROM "+table)
	if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][1].Text != "ignite" {
		t.Fatalf("query result=%+v err=%v", result, err)
	}
	meta := raw.(contract.MetadataProvider)
	namespaces, err := meta.Namespaces(ctx)
	if err != nil || len(namespaces) != 1 || namespaces[0].Ref.Schema != "PUBLIC" {
		t.Fatalf("Ignite namespaces=%+v err=%v", namespaces, err)
	}
	objects, err := meta.Browse(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "PUBLIC"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, object := range objects {
		if object.Ref.Name == table {
			found = true
		}
	}
	if !found {
		check, checkErr := q.Execute(ctx, "PUBLIC", "SELECT TABLE_NAME, TABLE_TYPE FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA='PUBLIC' AND TABLE_NAME='"+table+"'")
		t.Fatalf("Ignite table missing from metadata: %+v direct=%+v directErr=%v", objects, check, checkErr)
	}
	if _, err = meta.TableMetadata(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "PUBLIC"}.Object("table", table)); err != nil {
		t.Fatal(err)
	}
	session := raw.(*Session)
	page, err := session.Page(ctx, contract.PageRequest{Object: contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "PUBLIC"}.Object("table", table), Limit: 10})
	if err != nil || !page.Table.Editable || len(page.Rows) != 1 {
		t.Fatalf("Ignite3 editable page=%+v err=%v", page, err)
	}
	tx, err := session.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Apply(ctx, page.Table.Object, []contract.Edit{{Kind: "update", Identity: page.Identities[0], Original: page.Rows[0], Values: map[string]contract.Cell{"NAME": {Kind: contract.Text, Text: "edited"}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	updated, err := session.Page(ctx, contract.PageRequest{Object: page.Table.Object, Limit: 10})
	if err != nil || len(updated.Rows) != 1 || updated.Rows[0][1].Text != "edited" {
		t.Fatalf("Ignite3 edit result=%+v err=%v", updated, err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	recovered, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal("explicit recovery failed: ", err)
	}
	defer recovered.Close()
}

func TestIgniteV3RealSQLMetadataEditingAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_IGNITE3_IT") != "1" {
		t.Skip("requires explicit disposable Apache Ignite 3 broker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	p, _ := connections.Defaults(connections.Ignite3)
	p.ID, p.Name, p.Host, p.Port = 11003, "Ignite 3 integration", "127.0.0.1", 10800
	raw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	q, err := raw.(contract.QueryProvider).ReserveQuery(uint64(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	table := "NYADB_IGNITE3_IT"
	defer q.Release()
	if _, err = q.Execute(ctx, "PUBLIC", "DROP TABLE IF EXISTS "+table); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Execute(ctx, "PUBLIC", "CREATE TABLE "+table+" (ID INT PRIMARY KEY, NAME VARCHAR)"); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Execute(ctx, "PUBLIC", "INSERT INTO "+table+" (ID, NAME) VALUES (1, 'ignite3')"); err != nil {
		t.Fatal(err)
	}
	result, err := q.Execute(ctx, "PUBLIC", "SELECT ID, NAME FROM "+table)
	if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][1].Text != "ignite3" {
		t.Fatalf("query result=%+v err=%v", result, err)
	}
	meta := raw.(contract.MetadataProvider)
	namespaces, err := meta.Namespaces(ctx)
	if err != nil || len(namespaces) == 0 {
		t.Fatalf("Ignite3 namespaces=%+v err=%v", namespaces, err)
	}
	objects, err := meta.Browse(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "PUBLIC"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, object := range objects {
		if object.Ref.Name == table {
			found = true
		}
	}
	if !found {
		t.Fatalf("Ignite3 table missing from metadata: %+v", objects)
	}
	if _, err = meta.TableMetadata(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "PUBLIC"}.Object("table", table)); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	recovered, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal("explicit recovery failed: ", err)
	}
	defer recovered.Close()
}
