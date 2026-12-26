package engines

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"
)

func TestKWDBNativeNamespacesFixture(t *testing.T) {
	m, s, p := kwdbFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	schema := fmt.Sprintf("Nyadb Namespace %d", time.Now().UnixNano())
	if _, err := s.db.ExecContext(ctx, "CREATE SCHEMA "+quote(schema)); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if _, err := s.db.ExecContext(cleanup, "DROP SCHEMA "+quote(schema)+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	names, err := s.Schemas(ctx)
	if err != nil || !slices.Contains(names, schema) || slices.Contains(names, "kwdb_internal") {
		t.Fatalf("schema list %v: %v", names, err)
	}
	lease, err := s.ReserveQuery(201)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	for _, target := range []string{schema, "public", schema} {
		result, err := lease.Execute(ctx, target, "SELECT current_schema()")
		if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][0].Text != target {
			t.Fatalf("target schema %q: %v %+v", target, err, result)
		}
	}
	if _, err := lease.Execute(ctx, schema+"_absent", "SELECT 1"); err == nil {
		t.Fatal("absent schema accepted")
	}
	p.ID++
	p.PostgreSQLOptions.DefaultSchema = schema
	if err := m.Connect(ctx, p, os.Getenv("NYADB_KWDB_PASSWORD")); err != nil {
		t.Fatal(err)
	}
	configured, err := m.Session(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	var actual string
	if err := configured.db.QueryRowContext(ctx, "SELECT current_schema()").Scan(&actual); err != nil || actual != schema {
		t.Fatalf("metadata startup schema %q: %v", actual, err)
	}
	second, err := configured.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	result, err := second.Execute(ctx, "SELECT current_schema()")
	if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][0].Text != schema {
		t.Fatalf("SQL startup schema: %v %+v", err, result)
	}
}
