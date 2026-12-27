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

func TestHive4RealSQLMetadataAndReadOnlyRecovery(t *testing.T) {
	if os.Getenv("NYADB_HIVE_IT") != "1" {
		t.Skip("requires explicit disposable Apache HiveServer2")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	p, _ := connections.Defaults(connections.Hive)
	p.ID, p.Name, p.Host, p.Port, p.Username = 11004, "Hive 4 integration", "127.0.0.1", 10000, "hive"
	raw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	q, err := raw.(contract.QueryProvider).ReserveQuery(uint64(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	if _, err = q.Execute(ctx, "default", "DROP TABLE IF EXISTS NYADB_HIVE_IT"); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Execute(ctx, "default", "CREATE TABLE NYADB_HIVE_IT (id INT, name STRING)"); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Execute(ctx, "default", "INSERT INTO NYADB_HIVE_IT VALUES (1, 'hive4')"); err != nil {
		t.Fatal(err)
	}
	result, err := q.Execute(ctx, "default", "SELECT id, name FROM NYADB_HIVE_IT")
	if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][1].Text != "hive4" {
		t.Fatalf("Hive query result=%+v err=%v", result, err)
	}
	meta := raw.(contract.MetadataProvider)
	namespaces, err := meta.Namespaces(ctx)
	if err != nil || len(namespaces) == 0 {
		t.Fatalf("Hive namespaces=%+v err=%v", namespaces, err)
	}
	objects, err := meta.Browse(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "default"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, object := range objects {
		if strings.EqualFold(object.Ref.Name, "NYADB_HIVE_IT") {
			found = true
		}
	}
	if !found {
		t.Fatalf("Hive table missing from metadata: %+v", objects)
	}
	if describe, describeErr := q.Execute(ctx, "default", "DESCRIBE default.nyadb_hive_it"); describeErr != nil {
		t.Fatalf("Hive direct describe failed: %+v", describeErr)
	} else {
		t.Logf("Hive describe=%+v", describe)
	}
	structure, err := meta.TableMetadata(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "default"}.Object("table", "NYADB_HIVE_IT"))
	if err != nil || len(structure.Columns) != 2 || structure.Editable {
		t.Fatalf("Hive structure=%+v err=%v", structure, err)
	}
	page, err := raw.(*Session).Page(ctx, contract.PageRequest{Object: contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "default"}.Object("table", "NYADB_HIVE_IT"), Limit: 10})
	if err != nil || len(page.Rows) != 1 || page.Rows[0][1].Text != "hive4" || page.Table.Editable {
		t.Fatalf("Hive page=%+v err=%v", page, err)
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
