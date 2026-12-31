package engines

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestPostgresURIRealPipeline(t *testing.T) {
	if os.Getenv("NYADB_POSTGRES_IT") != "1" {
		t.Skip("requires dedicated disposable PostgreSQL fixture")
	}
	port, err := strconv.ParseUint(os.Getenv("NYADB_POSTGRES_PORT"), 10, 16)
	if err != nil || port == 0 {
		t.Fatal("requires dedicated NYADB_POSTGRES_PORT")
	}
	ctx := context.Background()
	parsed, err := connections.ParseURI(fmt.Sprintf("postgres://nyadb_it@127.0.0.1:%d/nyadb_it?sslmode=disable", port))
	if err != nil || parsed.Profile.Kind != connections.PostgreSQL {
		t.Fatalf("postgres URI: %v", err)
	}
	p := parsed.Profile
	p.ID = 9842
	m := NewManager()
	defer m.Close()
	if err := m.Connect(ctx, p, ""); err != nil {
		t.Fatal(err)
	}
	s, err := m.Session(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("nyadb_uri_%d", time.Now().UnixNano())
	run(t, s, "CREATE SCHEMA "+schema)
	defer func() {
		cleanup := NewManager()
		defer cleanup.Close()
		if err := cleanup.Connect(ctx, p, ""); err != nil {
			t.Error(err)
			return
		}
		session, err := cleanup.Session(p.ID)
		if err != nil {
			t.Error(err)
			return
		}
		run(t, session, "DROP SCHEMA "+schema+" CASCADE")
	}()
	r := run(t, s, fmt.Sprintf("CREATE TABLE %[1]s.items(id integer PRIMARY KEY, label text); INSERT INTO %[1]s.items VALUES (1, 'before')", schema))
	if len(r.Steps) != 2 {
		t.Fatalf("DDL/query pipeline did not retain statements: %#v", r)
	}
	n := s.Namespace(schema)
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
	if err = m.Connect(ctx, p, ""); err != nil {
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
	result, err := lease.Execute(ctx, "SELECT label FROM "+schema+".items")
	lease.Close()
	if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][0].Text != "after" {
		t.Fatalf("recovery lost committed data: %#v err=%v", result, err)
	}
}
