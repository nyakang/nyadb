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

func TestSpark353RealSQLMetadataAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_SPARK_IT") != "1" {
		t.Skip("requires explicit disposable Apache Spark Thrift Server")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	p, _ := connections.Defaults(connections.Spark)
	p.ID, p.Name, p.Host, p.Port, p.Username = 11005, "Spark SQL 3.5 integration", "127.0.0.1", 10001, "spark"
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
	if _, err = q.Execute(ctx, "default", "DROP TABLE IF EXISTS NYADB_SPARK_IT"); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Execute(ctx, "default", "CREATE TABLE NYADB_SPARK_IT (id INT, name STRING) USING parquet"); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Execute(ctx, "default", "INSERT INTO NYADB_SPARK_IT VALUES (1, 'spark3')"); err != nil {
		t.Fatal(err)
	}
	result, err := q.Execute(ctx, "default", "SELECT id, name FROM NYADB_SPARK_IT")
	if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][1].Text != "spark3" {
		t.Fatalf("Spark query result=%+v err=%v", result, err)
	}
	meta := raw.(contract.MetadataProvider)
	namespaces, err := meta.Namespaces(ctx)
	if err != nil || len(namespaces) == 0 {
		t.Fatalf("Spark namespaces=%+v err=%v", namespaces, err)
	}
	objects, err := meta.Browse(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "default"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, object := range objects {
		if strings.EqualFold(object.Ref.Name, "NYADB_SPARK_IT") {
			found = true
		}
	}
	if !found {
		t.Fatalf("Spark table missing from metadata: %+v", objects)
	}
	structure, err := meta.TableMetadata(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "default"}.Object("table", "NYADB_SPARK_IT"))
	if err != nil || len(structure.Columns) != 2 || structure.Editable {
		t.Fatalf("Spark structure=%+v err=%v", structure, err)
	}
	page, err := raw.(*Session).Page(ctx, contract.PageRequest{Object: contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "default"}.Object("table", "NYADB_SPARK_IT"), Limit: 10})
	if err != nil || len(page.Rows) != 1 || page.Rows[0][1].Text != "spark3" || page.Table.Editable {
		t.Fatalf("Spark page=%+v err=%v", page, err)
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
