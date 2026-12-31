package engines

import (
	"context"
	"fmt"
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
	verifyThriftWorkbench(t, connections.Hive, "")
}

func verifyThriftWorkbench(t *testing.T, kind connections.Kind, storage string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	p, _ := connections.Defaults(kind)
	p.ID, p.Name, p.Host = 11004, string(kind)+" integration", "127.0.0.1"
	verifyThriftSession(t, ctx, p, storage)
	recovered, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal("explicit recovery failed", err)
	}
	defer recovered.Close()
}

func verifyThriftSession(t *testing.T, ctx context.Context, p connections.Profile, storage string) {
	t.Helper()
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
	table := fmt.Sprintf("nyadb_%s_%d", p.Kind, time.Now().UnixNano())
	if _, err = q.Execute(ctx, "default", "CREATE TABLE "+table+" (id INT, name STRING)"+storage); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := q.Execute(ctx, "default", "DROP TABLE "+table); err != nil {
			t.Error(err)
		}
	}()
	if _, err = q.Execute(ctx, "default", "INSERT INTO "+table+" VALUES (1, 'thrift')"); err != nil {
		t.Fatal(err)
	}
	result, err := q.Execute(ctx, "default", "SELECT id, name FROM "+table)
	if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][1].Text != "thrift" {
		t.Fatalf("Thrift query result=%+v err=%v", result, err)
	}
	meta := raw.(contract.MetadataProvider)
	namespaces, err := meta.Namespaces(ctx)
	if err != nil || len(namespaces) == 0 {
		t.Fatalf("Thrift namespaces=%+v err=%v", namespaces, err)
	}
	n := raw.(*Session).Namespace("default")
	objects, err := meta.Browse(ctx, n)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, object := range objects {
		if strings.EqualFold(object.Ref.Name, table) {
			found = true
		}
	}
	if !found {
		t.Fatalf("Thrift table missing from metadata: %+v", objects)
	}
	structure, err := meta.TableMetadata(ctx, n.Object("table", table))
	if err != nil || len(structure.Columns) != 2 || structure.Editable {
		t.Fatalf("Thrift structure=%+v err=%v", structure, err)
	}
	page, err := raw.(*Session).Page(ctx, contract.PageRequest{Object: n.Object("table", table), Limit: 10})
	if err != nil || len(page.Rows) != 1 || page.Rows[0][1].Text != "thrift" || page.Table.Editable {
		t.Fatalf("Thrift page=%+v err=%v", page, err)
	}
	verifyHiveGrid(t, ctx, raw.(*Session), structure.Object)
	verifyThriftNulls(t, ctx, q, "default")
}

func verifyThriftNulls(t *testing.T, ctx context.Context, q contract.QueryLease, schema string) {
	t.Helper()
	set, err := q.Execute(ctx, schema, "SELECT CAST(NULL AS INT) AS i,0 AS i,CAST(NULL AS BOOLEAN) AS b,false AS f,CAST(NULL AS STRING) AS s,'' AS blank,CAST(NULL AS DECIMAL(9,2)) AS d, CAST(23.43 AS DECIMAL(9,2)) AS price,CAST(NULL AS BINARY) AS bin,CAST(unhex('00FF') AS BINARY) AS val")
	if err != nil || len(set.Sets) != 1 || len(set.Sets[0].Rows) != 1 {
		t.Fatal("nullable query", err)
	}
	row := set.Sets[0].Rows[0]
	if len(row) != 10 || row[0].Kind != contract.Null || row[1].Text != "0" || row[2].Kind != contract.Null || row[3].Text != "false" || row[4].Kind != contract.Null || row[5].Kind != contract.Text || row[5].Text != "" || row[6].Kind != contract.Null || row[7].Kind != contract.Decimal || row[7].Text != "23.43" || row[8].Kind != contract.Null || row[9].Kind != contract.Binary || string(row[9].Bytes) != "\x00\xff" {
		t.Fatal("nullable values", row)
	}
}

func verifyHiveGrid(t *testing.T, ctx context.Context, s *Session, o contract.ObjectRef) {
	t.Helper()
	if tx, err := s.Begin(ctx); err == nil {
		tx.Close()
		t.Fatal("driver offered rollback without a server transaction")
	}
	r := s.DataRuntime()
	p, err := r.AdvancedLoader(ctx, o.ProfileID, o.Schema, o.Name, contract.DataOptions{Object: o, Limit: 3, FilterColumn: "id", FilterMode: "equal", FilterValue: "1", SortColumn: "id"})
	if err != nil || p.Object != o || !p.LiveRead || len(p.Rows) != 1 || p.Rows[0][0].Text != "1" {
		t.Fatal("grid", p, err)
	}
}
