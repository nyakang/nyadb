package engines

import (
	"context"
	"errors"
	"fmt"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/schemaddl"
	"testing"
	"time"
)

func TestKWDBNativeDesignAddRenameDropFixture(t *testing.T) {
	_, s, p := kwdbFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	schema := fmt.Sprintf("nyadb_kwdb_design_%d", time.Now().UnixNano()%1000000000)
	_, _ = s.db.ExecContext(ctx, "DROP SCHEMA IF EXISTS "+quote(schema)+" CASCADE")
	if _, err := s.db.ExecContext(ctx, "CREATE SCHEMA "+quote(schema)+"; CREATE TABLE "+quote(schema)+".original (id INT8 PRIMARY KEY, note STRING)"); err != nil {
		t.Fatal(err)
	}
	defer s.db.ExecContext(context.Background(), "DROP SCHEMA "+quote(schema)+" CASCADE")
	target := contract.SchemaDesignTarget{Object: contract.ObjectRef{ProfileID: p.ID, Catalog: p.Database, Schema: schema, Kind: "table", Name: "original"}, Generation: s.Generation()}
	original, err := s.kwdbDesignSnapshot(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if !original.Schema.Exists || original.Schema.Engine != "kwdb" || len(original.Schema.Table.Columns()) != 2 {
		t.Fatalf("snapshot %#v", original)
	}
	desired := original.Schema.Table.Clone()
	desired.Clauses = append(desired.Clauses, schemaddl.Clause{ID: "new:note2", Kind: "column", Name: "note2", SQL: "INT8"})
	plan, err := s.kwdbDesignPlan(contract.SchemaDesignRequest{Original: original, Desired: desired, AllowColumnDrop: true})
	if err != nil || plan.Mode != "add_column" {
		t.Fatalf("plan %#v %v", plan, err)
	}
	multi := desired.Clone()
	multi.Clauses = append(multi.Clauses, schemaddl.Clause{ID: "new:note3", Kind: "column", Name: "note3", SQL: "INT8"})
	if _, err := s.kwdbDesignPlan(contract.SchemaDesignRequest{Original: original, Desired: multi, AllowColumnDrop: true}); !errors.Is(err, schemaddl.ErrUnsupported) {
		t.Fatalf("multiple existing-table additions were accepted: %v", err)
	}
	applied := s.kwdbDesignApply(ctx, contract.SchemaDesignRequest{Original: original, Desired: desired, AllowColumnDrop: true})
	if applied.Error != nil || applied.State != "committed" || !applied.Verified || applied.Actual == nil {
		t.Fatalf("add %#v", applied)
	}
	renamed := applied.Actual.Clone()
	renamed.Schema.Table.Name = "renamed"
	rename := s.kwdbDesignApply(ctx, contract.SchemaDesignRequest{Original: *applied.Actual, Desired: renamed.Schema.Table, AllowColumnDrop: true})
	if rename.Error != nil || rename.State != "committed" || rename.Actual == nil || rename.Actual.Target.Object.Name != "renamed" {
		t.Fatalf("rename state=%s err=%v actual=%#v", rename.State, rename.Error, rename.Actual)
	}
	if next := s.kwdbDesignApply(ctx, contract.SchemaDesignRequest{Original: original, Desired: desired}); !errors.Is(next.Error, schemaddl.ErrConflict) {
		t.Fatalf("stale design accepted: %#v", next)
	}
	dropped := s.kwdbDesignDrop(ctx, rename.Actual.Clone())
	if dropped.Error != nil || dropped.State != "committed" || !dropped.Verified || dropped.Actual == nil || dropped.Actual.Schema.Exists {
		t.Fatalf("drop %#v err=%v", dropped, dropped.Error)
	}
}
