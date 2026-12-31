package schemaagent

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// This EXPRESS release accepts a declared primary key and commits duplicate
// values. Verify that neither edit rights nor stable ordering follow from it.
func verifyGBase8a(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, o contract.ObjectRef) {
	t.Helper()
	if o.Schema != "" || o.Catalog != s.catalog || contract.ComposeData(s).Saver != nil {
		t.Fatal("database or grid permissions")
	}
	name := fmt.Sprintf("nyadup%d", time.Now().UnixNano())
	target := quote(o.Catalog) + "." + quote(name)
	run := func(sql string) {
		t.Helper()
		if _, err := q.Execute(ctx, o.Catalog, sql); err != nil {
			t.Fatal("GBase 8a SQL", err)
		}
	}
	run("CREATE TABLE " + target + " (id INTEGER PRIMARY KEY, label VARCHAR(120))")
	defer run("DROP TABLE " + target)
	run("INSERT INTO " + target + " VALUES(1,'first')")
	run("INSERT INTO " + target + " VALUES(1,'second')")
	ref := o.Namespace().Object("table", name)
	page, err := s.DataReads().AdvancedLoader(ctx, o.ProfileID, o.Catalog, name, contract.DataOptions{Limit: 10, Object: ref, SortColumn: "label"})
	if err != nil || page.Object != ref || page.Database != o.Catalog || page.StableOrder || page.Editable == nil || *page.Editable || len(page.Rows) != 2 || page.Rows[0][0].Text != "1" || page.Rows[1][0].Text != "1" || page.RowSnapshots[0] != nil {
		t.Fatal("unenforced primary key", err)
	}
	verifyGBaseSwitch(t, ctx, s, q, name)
}

// The isolated account has a second writable database for USE and identity checks.
func verifyGBaseSwitch(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, name string) {
	t.Helper()
	other := "nyadb_alt"
	databases, err := s.Namespaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, db := range databases {
		if db.Ref == s.Namespace(other) && db.Label == other {
			found = true
		}
	}
	if !found {
		t.Fatal("missing second database")
	}
	run := func(db, stmt string) contract.SQLResult {
		t.Helper()
		result, err := q.Execute(ctx, db, stmt)
		if err != nil {
			t.Fatal("database switch", err)
		}
		return result
	}
	run(other, "CREATE TABLE "+quote(name)+" (id INTEGER NOT NULL,label VARCHAR(120))")
	defer run(other, "DROP TABLE "+quote(name))
	result := run(other, "INSERT INTO "+quote(name)+" VALUES(3,'a\\'b;c'); # ignored ;\nSELECT DATABASE(),label FROM "+quote(name))
	if len(result.Steps) != 2 || result.AffectedRows != 1 || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][0].Text != other || result.Sets[0].Rows[0][1].Text != "a'b;c" {
		t.Fatal("quoted multi-statement script")
	}
	for _, db := range []string{other, s.catalog} {
		ref := s.Namespace(db).Object("table", name)
		page, err := s.DataReads().AdvancedLoader(ctx, s.id, db, name, contract.DataOptions{Object: ref, Limit: 10, SortColumn: "label"})
		if err != nil || page.Object != ref || page.Database != db || db == other && len(page.Rows) != 1 || db != other && len(page.Rows) != 2 {
			t.Fatal("cross-database grid", db, err)
		}
		r := run(db, "SELECT DATABASE()")
		if r.Sets[0].Rows[0][0].Text != db {
			t.Fatal("database switch lost")
		}
	}
}
