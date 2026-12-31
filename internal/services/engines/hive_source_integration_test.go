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

func TestKyuubiSparkSQLWorkbench(t *testing.T) {
	if os.Getenv("NYADB_KYUUBI_IT") != "1" {
		t.Skip("requires disposable Kyuubi with Spark SQL on loopback")
	}
	verifyHiveSourceWorkbench(t, "kyuubi://kyuubi@127.0.0.1?auth=NONE", "USING parquet", "Physical Plan")
}

func TestImpalaWorkbench(t *testing.T) {
	if os.Getenv("NYADB_IMPALA_IT") != "1" {
		t.Skip("requires disposable Impala daemon with a metastore on loopback")
	}
	verifyHiveSourceWorkbench(t, "impala://impala@127.0.0.1?auth=NOSASL", "STORED AS PARQUET", "Resource Reservation")
}

func verifyHiveSourceWorkbench(t *testing.T, endpoint, storage, planMarker string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	uri, err := connections.ParseURI(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	p := uri.Profile
	p.ID = 1826
	descriptor, _ := connections.Describe(p.Kind)
	open := func() (*Session, contract.QueryLease) {
		t.Helper()
		raw, err := OpenSession(ctx, p, "")
		if err != nil {
			t.Fatal(err)
		}
		s := raw.(*Session)
		q, err := s.ReserveQuery(1)
		if err != nil {
			s.Close()
			t.Fatal(err)
		}
		return s, q
	}
	s, q := open()
	defer s.Close()
	defer q.Release()
	run := func(schema, sql string) contract.SQLResult {
		t.Helper()
		r, err := q.Execute(ctx, schema, sql)
		if err != nil {
			t.Fatal(sql, err)
		}
		return r
	}
	db := fmt.Sprintf("nyahs%d", time.Now().UnixNano())
	run("default", "CREATE DATABASE "+db)
	defer func() { run("default", "DROP DATABASE "+db+" CASCADE") }()
	run(db, "CREATE TABLE items (id INT,label STRING) "+storage)
	run(db, "INSERT INTO items VALUES (1,'中文'),(2,NULL),(3,''),(4,repeat('a',1050))")
	run(db, "CREATE VIEW summary AS SELECT id,label FROM items")
	desc := run(db, "DESCRIBE items")
	if len(desc.Sets) != 1 || len(desc.Sets[0].Rows) != 2 || desc.Sets[0].Rows[1][0].Text != "label" {
		t.Fatal("DESCRIBE", desc.Sets)
	}
	plan := run(db, "EXPLAIN SELECT label FROM items")
	if len(plan.Sets) != 1 || len(plan.Sets[0].Rows) == 0 || !strings.Contains(plan.Sets[0].Rows[0][0].Text, planMarker) {
		t.Fatal("explain", plan.Sets)
	}
	result := run(db, "SELECT current_database(),current_user(),version()")
	if len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][0].Text != db || result.Sets[0].Rows[0][1].Text != p.Username {
		t.Fatal("wrong query namespace or user", result.Sets)
	}
	other, err := s.ReserveQuery(2)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Release()
	check, err := other.Execute(ctx, "default", "SELECT current_database()")
	if err != nil || check.Sets[0].Rows[0][0].Text != "default" || run(db, "SELECT current_database()").Sets[0].Rows[0][0].Text != db {
		t.Fatal("physical schema crossed documents", err)
	}
	n := s.Namespace(db)
	schemas, err := s.Namespaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, v := range schemas {
		found = found || v.Ref == n
	}
	if !found {
		t.Fatal("schema missing")
	}
	items, err := s.Browse(ctx, n)
	if err != nil || len(items) != 2 {
		t.Fatal("objects", items, err)
	}
	r := s.DataRuntime()
	for _, item := range items {
		o := item.Ref
		if o != n.Object("table", "items") && o != n.Object("view", "summary") {
			t.Fatal("wrong object", o)
		}
		meta, err := s.TableMetadata(ctx, o)
		if err != nil || meta.Object != o || meta.Editable || len(meta.Columns) != 2 || !strings.Contains(meta.Definition, strings.ToUpper(o.Kind)) {
			t.Fatal("structure", meta, err)
		}
		info, err := r.TableInfo(ctx, p.ID, db, o.Name)
		if err != nil || info.Engine != descriptor.Label || (info.Kind == "VIEW") != (o.Kind == "view") {
			t.Fatal("inspector", info, err)
		}
		verifyHiveGrid(t, ctx, s, o)
		filtered, err := r.AdvancedLoader(ctx, p.ID, db, o.Name, contract.DataOptions{Object: o, Limit: 2, FilterColumn: "label", FilterMode: "equal", FilterValue: "中文"})
		if err != nil || len(filtered.Rows) != 1 || filtered.Rows[0][0].Text != "1" {
			t.Fatal("text filter", err)
		}
		count, err := r.Count(ctx, p.ID, db, o.Name)
		if err != nil || count != 4 {
			t.Fatal("count", count, err)
		}
		page, err := r.AdvancedLoader(ctx, p.ID, db, o.Name, contract.DataOptions{Object: o, Offset: 1, Limit: 2, SortColumn: "id"})
		if err != nil || !page.LiveRead || !page.HasMore || len(page.Rows) != 2 || !page.Rows[0][1].Null || page.Rows[1][1].Null || page.Rows[1][1].Text != "" {
			t.Fatal("offset or NULL", page, err)
		}
		long, err := r.AdvancedLoader(ctx, p.ID, db, o.Name, contract.DataOptions{Object: o, Limit: 1, SortColumn: "id", SortDescending: true})
		if err != nil || len(long.Rows) != 1 || !long.Rows[0][1].Truncated || len(long.Rows[0][1].Text) != 1024 {
			t.Fatal("preview", long, err)
		}
	}
	verifyThriftNulls(t, ctx, q, db)
	if p.Kind == connections.Impala {
		// Exercise the driver directly as QueryContext may receive a statement
		// which returns no schema. The next real query must still succeed.
		if rows, err := s.db.QueryContext(ctx, "USE default"); err == nil {
			rows.Close()
			t.Fatal("expected missing result metadata")
		}
		o := n.Object("table", "items")
		first, err := r.AdvancedLoader(ctx, p.ID, db, o.Name, contract.DataOptions{Object: o, Limit: 2})
		if err != nil || first.StableOrder || !first.LiveRead || !first.HasMore || len(first.Rows) != 2 || first.Rows[0][0].Text != "1" {
			t.Fatal("default order", err)
		}
		low, err := s.Page(ctx, contract.PageRequest{Object: o, Limit: 1, Offset: 2})
		if err != nil || len(low.Rows) != 1 || low.Rows[0][0].Text != "3" {
			t.Fatal("default offset", err)
		}
		run(db, "CREATE TABLE typed (id INT,flag BOOLEAN,price DECIMAL(9,2),created DATE,payload BINARY) STORED AS PARQUET")
		run(db, "INSERT INTO typed VALUES (1,true,12.30,DATE '2020-01-01',CAST(unhex('000fff') AS BINARY))")
		for col, value := range map[string]string{"price": "12.30", "flag": "true", "created": "2020-01-01"} {
			page, err := r.AdvancedLoader(ctx, p.ID, db, "typed", contract.DataOptions{Limit: 2, FilterColumn: col, FilterMode: "equal", FilterValue: value})
			if err != nil || len(page.Rows) != 1 || string(page.Rows[0][4].Value.Bytes) != "\x00\x0f\xff" {
				t.Fatal("typed filter", col, err)
			}
		}
	}
	if _, err := s.Browse(ctx, contract.NamespaceRef{ProfileID: p.ID + 1, Schema: db, Catalog: p.Database}); err == nil {
		t.Fatal("foreign identity")
	}
	if _, err := q.Execute(ctx, db, "SELECT * FROM missing_table"); err == nil {
		t.Fatal("expected query failure")
	}
	old := q
	other.Release()
	q.Release()
	s.Close()
	if _, err := old.Execute(ctx, db, "DROP TABLE items"); err == nil {
		t.Fatal("stale lease executed")
	}
	s, q = open()
	// Release the new lease after dropping the unique schema.
	t.Cleanup(func() { q.Release(); s.Close() })
	if got := run(db, "SELECT COUNT(*) FROM items"); got.Sets[0].Rows[0][0].Text != "4" {
		t.Fatal("recovery", got.Sets)
	}
}

// Use an isolated server with an IP-only certificate trusted by the test
// process via SSL_CERT_FILE. No changes to the host trust store are required.
func TestKyuubiBinaryTLS(t *testing.T) {
	if os.Getenv("NYADB_KYUUBI_TLS_IT") != "1" {
		t.Skip("requires Kyuubi TLS with a trusted 127.0.0.1 certificate")
	}
	verifyHiveSourceTLS(t, "kyuubi")
}

func TestImpalaBinaryTLS(t *testing.T) {
	if os.Getenv("NYADB_IMPALA_TLS_IT") != "1" {
		t.Skip("requires Impala TLS with a trusted 127.0.0.1 certificate")
	}
	verifyHiveSourceTLS(t, "impala")
}

func verifyHiveSourceTLS(t *testing.T, product string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	for _, tc := range []struct{ uri, mode string }{
		{product + "s://" + product + "@127.0.0.1/default", "verify-full"},
		{product + "://" + product + "@127.0.0.1/default?sslmode=require", "require"},
		{product + "s://" + product + "@localhost/default", "verify-full"},
	} {
		parsed, err := connections.ParseURI(tc.uri)
		p := parsed.Profile
		if err != nil || p.TLSMode != tc.mode {
			t.Fatalf("expected %s: %v", tc.mode, err)
		}
		p.ID = 1845
		raw, err := OpenSession(ctx, p, "")
		if p.Host == "localhost" {
			if err == nil {
				raw.Close()
				t.Fatal("accepted certificate for a different name")
			}
			if !strings.Contains(err.Error(), "x509") {
				t.Fatal("unexpected TLS failure", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(p.TLSMode, err)
		}
		q, err := raw.(contract.QueryProvider).ReserveQuery(1)
		if err != nil {
			raw.Close()
			t.Fatal(err)
		}
		result, err := q.Execute(ctx, "default", "SELECT current_user()")
		q.Release()
		raw.Close()
		if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][0].Text != p.Username {
			t.Fatal("TLS query", err)
		}
	}
}
