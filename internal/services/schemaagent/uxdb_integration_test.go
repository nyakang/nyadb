package schemaagent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// Use only catalog objects. No bootstrap SQL or writable database is required.
func verifyUXDBCatalog(t *testing.T, ctx context.Context, s *Session, p connections.Profile, password string) {
	t.Helper()
	n := s.Namespace("ux_catalog")
	if n.Catalog != p.Database || n.Schema != "ux_catalog" || s.Capabilities().EditableTables || s.DataEdits().Saver != nil {
		t.Fatal("scope")
	}
	table := n.Object("table", "ux_description")
	view := n.Object("view", "ux_tables")
	m, err := s.TableMetadata(ctx, table)
	if err != nil || m.Object != table || len(m.Columns) != 4 || m.Columns[0].Type != "oid" || m.Columns[0].DataType != "oid" || m.Columns[3].DataType != "text" || len(m.Indexes) == 0 || !m.Indexes[0].Unique || !strings.Contains(m.Definition, "CREATE TABLE") {
		t.Fatal("description", err)
	}
	if m, err = s.TableMetadata(ctx, view); err != nil || m.Object != view || !strings.Contains(m.Definition, "ux_class") {
		t.Fatal("view", err)
	}
	if m, err = s.TableMetadata(ctx, n.Object("table", "ux_collation")); err != nil || len(m.Indexes) < 2 {
		t.Fatal("implicit oid", err)
	}
	wrong := table
	wrong.Catalog = "unknown"
	if _, err = s.TableMetadata(ctx, wrong); !errors.Is(err, connections.ErrInvalid) {
		t.Fatal("foreign catalog", err)
	}
	reads := s.DataReads()
	opt := contract.DataOptions{Object: table, Limit: 1, Sorts: []contract.DataSortRule{{Column: "objoid"}, {Column: "classoid"}, {Column: "objsubid"}}}
	first, err := reads.AdvancedLoader(ctx, p.ID, n.Schema, table.Name, opt)
	if err != nil || len(first.Rows) != 1 || !first.HasMore || first.Editable == nil || *first.Editable || first.RowSnapshots[0] != nil || first.Rows[0][0].Value.Kind != contract.Integer || first.Rows[0][3].Value.Kind != contract.Text {
		t.Fatal("page", err)
	}
	opt.Offset = 1
	next, err := reads.AdvancedLoader(ctx, p.ID, n.Schema, table.Name, opt)
	if err != nil || len(next.Rows) != 1 || first.Rows[0][0].Text == next.Rows[0][0].Text && first.Rows[0][1].Text == next.Rows[0][1].Text && first.Rows[0][2].Text == next.Rows[0][2].Text {
		t.Fatal("offset", err)
	}
	count, err := reads.Count(ctx, p.ID, n.Schema, table.Name)
	if err != nil || count < 2 {
		t.Fatal("count", err)
	}
	opt = contract.DataOptions{Object: view, Limit: 2, FilterColumn: "tablename", FilterMode: "equal", FilterValue: "ux_namespace"}
	page, err := reads.AdvancedLoader(ctx, p.ID, n.Schema, view.Name, opt)
	if err != nil || len(page.Rows) != 1 || page.Rows[0][0].Text != n.Schema || page.Rows[0][4].Value.Kind != contract.Boolean || strings.Contains(page.QuerySQL, opt.FilterValue) {
		t.Fatal("filtered view", err)
	}
	q, err := s.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	file := q.(contract.QueryFileLease)
	r, err := file.ExecuteFile(ctx, n.Schema, strings.NewReader("\ufeffSELECT current_database(),current_schema();SELECT count(*) FROM ux_description;"))
	if err != nil || len(r.Sets) != 2 || len(r.Sets[0].Rows) != 1 || r.Sets[0].Rows[0][0].Text != p.Database || r.Sets[0].Rows[0][1].Text != n.Schema {
		t.Fatal("session", err)
	}
	r, err = q.Execute(ctx, n.Schema, "SELECT * FROM missing_nyadb_relation;SELECT 42")
	if err == nil || len(r.Steps) != 2 || r.Steps[1].State != "not_started" {
		t.Fatal("failure boundary", err)
	}
	if _, err = q.Execute(ctx, n.Schema, "SELECT 42"); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Execute(ctx, n.Schema, "SELECT 42"); !errors.Is(err, contract.ErrRevoked) {
		t.Fatal("revocation", err)
	}
	bad := p
	bad.Database = "nyadb_absent"
	if other, e := (Provider{}).Open(ctx, bad, password); e == nil {
		other.Close()
		t.Fatal("foreign database")
	}
	bad = p
	bad.Username = "nyadb_absent_user"
	if other, e := (Provider{}).Open(ctx, bad, "invalid-test-credential"); e == nil {
		other.Close()
		t.Fatal("invalid user")
	}
}
