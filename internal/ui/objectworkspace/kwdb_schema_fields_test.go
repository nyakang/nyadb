package objectworkspace

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/schemaddl"
)

func kwdbSchemaFieldState(t *testing.T, exists bool) (*State, *Document, *ui.Tester, ui.Services) {
	t.Helper()
	w := &Session{ProfileID: 186, Generation: 7, Connected: true}
	target := func(id int64, database, table string) contract.SchemaDesignTarget {
		return contract.SchemaDesignTarget{Generation: 7, Object: contract.ObjectRef{ProfileID: id, Catalog: "defaultdb", Schema: database, Kind: "table", Name: table}}
	}
	base := schemaddl.Table{Name: "records", Clauses: []schemaddl.Clause{{ID: "column:1", Kind: "column", Name: "id", SQL: "INT8 PRIMARY KEY"}, {ID: "column:2", Kind: "column", Name: "note", SQL: "TEXT"}}}
	ops := contract.SchemaDesignOperations{
		CanApply: func(contract.SchemaDesignTarget) bool { return true },
		Apply: func(_ context.Context, r contract.SchemaDesignRequest) contract.SchemaDesignOutcome {
			actual := r.Original.Clone()
			actual.Schema.Exists = true
			actual.Schema.Table = r.Desired.Clone()
			actual.Target.Object.Name = r.Desired.Name
			return contract.SchemaDesignOutcome{State: "committed", Verified: true, Actual: &actual}
		},
		Snapshot: func(_ context.Context, target contract.SchemaDesignTarget) (contract.SchemaDesignSnapshot, error) {
			table := base.Clone()
			if !exists {
				table = schemaddl.Table{Name: target.Object.Name}
			}
			return contract.SchemaDesignSnapshot{Target: target, Schema: schemaddl.Snapshot{Engine: "kwdb", Exists: exists, Revision: "original", Table: table}}, nil
		},
		Plan: func(r contract.SchemaDesignRequest) (schemaddl.Plan, error) {
			if r.Desired.Name != r.Original.Schema.Table.Name {
				return schemaddl.Plan{Mode: "rename_table", SQL: []string{"ALTER TABLE " + r.Original.Target.Object.Name + " RENAME TO " + r.Desired.Name}}, nil
			}
			return schemaddl.Plan{Mode: "add_column", SQL: []string{"ALTER TABLE records ADD COLUMN note2 TEXT"}}, nil
		},
	}
	s := New(Dependencies{
		Session: func() Session { return *w }, SessionFor: func(int64) Session { return *w },
		Engine:       func(int64) string { return "kwdb" },
		Capabilities: func(int64) contract.Capabilities { return contract.Capabilities{DesignTables: true, Metadata: true} },
		Availability: func(_ int64, operation string, _ contract.SchemaDesignTarget) contract.Availability {
			return contract.Availability{Enabled: operation == "design_table"}
		},
		SchemaDesignFor: func(int64) contract.SchemaDesignOperations { return ops },
		SchemaTarget:    target,
	})
	d := s.OpenQualifiedStructure(1, target(186, "public", "records").Object, "表")
	if d == nil {
		t.Fatal("KWDB structure document did not open")
	}
	var services ui.Services
	tt := ui.NewTester(func(c *ui.Context) { services = c.Services(); s.Consume(services); s.View(c, d) }, 1000, 700)
	t.Cleanup(s.CloseAll)
	// Materialize MyGo services before starting the asynchronous snapshot
	// worker. A zero ui.Services value cannot invalidate the tester safely.
	tt.Frame()
	s.BeginDesign(d, services)
	deadline := time.Now().Add(3 * time.Second)
	for (d.schemaDesign == nil || !d.schemaDesign.loaded) && time.Now().Before(deadline) {
		tt.Frame()
	}
	if d.schemaDesign == nil || !d.schemaDesign.loaded {
		t.Fatal("KWDB schema form did not load")
	}
	return s, d, tt, services
}

func TestKWDBSchemaFieldFormKeepsNativeTypesAndExistingColumnsReadOnly(t *testing.T) {
	s, d, tt, _ := kwdbSchemaFieldState(t, true)
	if d.schemaDesign.original.Schema.Engine != "kwdb" || d.schemaDesign.draft.Clauses[0].SQL != "INT8 PRIMARY KEY" {
		t.Fatalf("KWDB form used a different grammar: %+v", d.schemaDesign.draft)
	}
	if err := tt.Click("添加字段"); err != nil {
		t.Fatal(err)
	}
	if len(d.schemaDesign.draft.Clauses) != 3 || !strings.HasPrefix(d.schemaDesign.draft.Clauses[2].ID, "new:") || d.schemaDesign.draft.Clauses[2].Name != "field_1" || d.schemaDesign.draft.Clauses[2].SQL != "TEXT" {
		t.Fatalf("KWDB add field draft: %+v", d.schemaDesign.draft.Clauses)
	}
	// An existing table cannot stage a second mutation until the first one has
	// been previewed and settled. Existing declarations retain their identities.
	before := len(d.schemaDesign.draft.Clauses)
	_ = tt.Click("添加字段")
	if len(d.schemaDesign.draft.Clauses) != before || d.schemaDesign.draft.Clauses[0].ID != "column:1" {
		t.Fatal("KWDB existing-field edit exposed a second pending mutation")
	}
	if err := s.PrepareSchemaDesign(d); err != nil || d.schemaDesign.plan == nil || d.schemaDesign.plan.Mode != "add_column" {
		t.Fatalf("KWDB pure plan was not used: %v %#v", err, d.schemaDesign.plan)
	}
}

func TestKWDBNewTableStartsWithNativePrimaryKeyDraft(t *testing.T) {
	_, d, tt, _ := kwdbSchemaFieldState(t, false)
	if len(d.schemaDesign.draft.Clauses) != 1 || d.schemaDesign.draft.Clauses[0].ID != "new:id" || d.schemaDesign.draft.Clauses[0].SQL != "INT8 PRIMARY KEY" {
		t.Fatalf("KWDB new-table draft: %+v", d.schemaDesign.draft)
	}
	if d.schemaDesign.draft.Postgres != nil {
		t.Fatal("KWDB draft unexpectedly exposed PostgreSQL table properties")
	}
	if err := tt.Click("添加字段"); err != nil {
		t.Fatal(err)
	}
	if len(d.schemaDesign.draft.Clauses) != 2 || d.schemaDesign.draft.Clauses[1].SQL != "TEXT" {
		t.Fatalf("KWDB new field type default: %+v", d.schemaDesign.draft.Clauses)
	}
}
