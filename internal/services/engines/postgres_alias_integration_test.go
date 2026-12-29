package engines

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// TestPostgresProductAliasRealPipeline exercises the DBX "postgres" product
// identity against a disposable PostgreSQL server. The alias must retain the
// complete PostgreSQL wire implementation while surviving close and recovery.
func TestPostgresProductAliasRealPipeline(t *testing.T) {
	if os.Getenv("NYADB_POSTGRES_IT") != "1" {
		t.Skip("requires dedicated disposable PostgreSQL fixture")
	}
	port, err := strconv.ParseUint(os.Getenv("NYADB_POSTGRES_PORT"), 10, 16)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	user, database, password := os.Getenv("NYADB_POSTGRES_USER"), os.Getenv("NYADB_POSTGRES_DATABASE"), os.Getenv("NYADB_POSTGRES_PASSWORD")
	if user == "" {
		user = "nyadb_it"
	}
	if database == "" {
		database = "nyadb_it"
	}
	p := connections.Profile{ID: 9842, Kind: connections.Postgres, Host: "127.0.0.1", Port: uint16(port), Database: database, Username: user, TLSMode: "disable"}
	m := NewManager()
	defer m.Close()
	if err := m.Connect(ctx, p, password); err != nil {
		t.Fatal(err)
	}
	s, err := m.Session(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s.kind != connections.Postgres || !s.kind.IsPostgreSQLFamily() {
		t.Fatalf("product identity was not preserved: %q", s.kind)
	}
	r := run(t, s, `CREATE SCHEMA nyadb_postgres_alias; CREATE TABLE nyadb_postgres_alias.items(id integer PRIMARY KEY, label text); INSERT INTO nyadb_postgres_alias.items VALUES (1, 'before')`)
	if len(r.Steps) != 3 {
		t.Fatalf("DDL/query pipeline did not retain statements: %#v", r)
	}
	n := s.Namespace("nyadb_postgres_alias")
	objects, err := s.Browse(ctx, n)
	if err != nil || len(objects) != 1 || objects[0].Ref.Kind != "table" {
		t.Fatalf("metadata pipeline: objects=%#v err=%v", objects, err)
	}
	page, err := s.Page(ctx, contract.PageRequest{Object: objects[0].Ref, Limit: 10})
	if err != nil || len(page.Rows) != 1 || !page.Table.Editable {
		t.Fatalf("data page/editability: page=%#v err=%v", page, err)
	}
	tx, err := s.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	edit := contract.Edit{Kind: "update", Identity: page.Identities[0], Original: page.Rows[0], Values: map[string]contract.Cell{"label": {Kind: contract.Text, Text: "after"}}}
	if _, err = tx.Apply(ctx, objects[0].Ref, []contract.Edit{edit}); err != nil {
		tx.Close()
		t.Fatal(err)
	}
	if _, err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	stale, err := s.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stale.Apply(ctx, objects[0].Ref, []contract.Edit{edit}); !errors.Is(err, ErrConflict) {
		stale.Close()
		t.Fatalf("stale edit was not rejected: %v", err)
	}
	stale.Close()
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if err = m.Connect(ctx, p, password); err != nil {
		t.Fatal(err)
	}
	recovered, err := m.Session(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := recovered.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	result, err := lease.Execute(ctx, `SELECT label FROM nyadb_postgres_alias.items`)
	lease.Close()
	if err != nil || len(result.Sets) != 1 || result.Sets[0].Rows[0][0].Text != "after" {
		t.Fatalf("recovery lost committed data: %#v err=%v", result, err)
	}
	_ = run(t, recovered, `DROP SCHEMA IF EXISTS nyadb_postgres_alias CASCADE`)
}
