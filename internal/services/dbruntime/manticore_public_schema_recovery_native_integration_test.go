package dbruntime

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/schemaddl"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
)

func TestManticoreNativePublicSchemaOriginalLossCancellationAndReplacement(t *testing.T) {
	f := manticorefixture.Read(t)
	var evidence []map[string]any
	for _, operation := range []string{"create", "add_column", "drop_column", "truncate", "drop"} {
		for _, failure := range []string{"drop_reply", "cancel", "replacement"} {
			t.Run(operation+"/"+failure, func(t *testing.T) {
				ctx := context.Background()
				m := New()
				RegisterBuiltins(m, nil)
				defer m.Close()
				p := f.Profile(t, 9301)
				control, err := m.ConnectSession(ctx, f.Profile(t, 9302), f.Secret())
				if err != nil {
					t.Fatal(err)
				}
				q, err := control.(contract.QueryProvider).ReserveQuery(9301)
				if err != nil {
					t.Fatal(err)
				}
				defer q.Release()
				run := func(sql string) contract.SQLResult {
					t.Helper()
					v, e := q.Execute(ctx, "Manticore", sql)
					if e != nil {
						t.Fatal(sql, e)
					}
					return v
				}
				table := fmt.Sprintf("nyadb_schema93_%d", time.Now().UnixNano())
				defer run("DROP TABLE IF EXISTS " + table)
				if operation != "create" {
					run("CREATE TABLE " + table + " (title text, qty integer)")
					run("INSERT INTO " + table + " (id,title,qty) VALUES (1,'original',7)")
				}
				gate := manticorefixture.NewPacketGate(t, f.Endpoint)
				proxied := manticorePublicGateProfile(t, p, gate)
				warm, err := m.ConnectSession(ctx, proxied, f.Secret())
				if err != nil {
					t.Fatal(err)
				}
				session, err := m.ConnectSession(ctx, proxied, f.Secret())
				if err != nil || session.Generation() <= warm.Generation() || session.Generation() < 2 {
					t.Fatal("public generation did not advance", err)
				}
				target := contract.SchemaDesignTarget{Object: m.Namespace(p.ID, "Manticore").Object("table", table), Generation: session.Generation()}
				lease, err := session.(contract.SchemaDesignDocumentsProvider).ReserveSchemaDesignDocument(contract.SchemaDesignDocumentRequest{DocumentID: "original-schema93", Target: target})
				if err != nil {
					t.Fatal(err)
				}
				defer lease.Close()
				ops := lease.Operations()
				original, err := ops.Snapshot(ctx, target)
				if err != nil || original.Target != target || original.Schema.Exists != (operation != "create") {
					t.Fatal("original public snapshot", err)
				}
				request := contract.SchemaDesignRequest{Original: original, Desired: original.Schema.Table.Clone()}
				var command string
				var execute func(context.Context) contract.SchemaDesignOutcome
				switch operation {
				case "create":
					request.Desired.Clauses = []schemaddl.Clause{{ID: "native:id", Kind: "column", Name: "id", SQL: "bigint"}, {ID: "new:title", Kind: "column", Name: "title", SQL: "text"}}
				case "add_column":
					request.Desired.Clauses = append(request.Desired.Clauses, schemaddl.Clause{ID: "new:added", Kind: "column", Name: "added", SQL: "integer"})
				case "drop_column":
					request.AllowColumnDrop = true
					request.Desired.Clauses = request.Desired.Clauses[:2]
				case "truncate", "drop":
					plan, e := schemaddl.PlanManticoreRTTableOperation(original.Schema, operation)
					if e != nil || len(plan.SQL) != 1 {
						t.Fatal("native operation plan", e)
					}
					command = plan.SQL[0]
					if operation == "truncate" {
						execute = func(ctx context.Context) contract.SchemaDesignOutcome { return ops.Truncate(ctx, original) }
					} else {
						execute = func(ctx context.Context) contract.SchemaDesignOutcome { return ops.Drop(ctx, original) }
					}
				}
				if execute == nil {
					plan, e := ops.Plan(request)
					if e != nil || len(plan.SQL) != 1 {
						t.Fatal("native apply plan", e)
					}
					command = plan.SQL[0]
					execute = func(ctx context.Context) contract.SchemaDesignOutcome { return ops.Apply(ctx, request) }
				}
				mode := "hold"
				if failure == "drop_reply" {
					mode = "drop"
				}
				observed := gate.Arm(command, mode)
				child, cancel := context.WithCancel(ctx)
				defer cancel()
				done := make(chan contract.SchemaDesignOutcome, 1)
				go func() { done <- execute(child) }()
				packet := manticorePublicObserved(t, observed)
				if len(packet) < 5 || packet[4] != 0 {
					t.Fatal("expected the original server OK before losing its response", packet)
				}
				var replacement contract.Session
				if failure == "cancel" {
					cancel()
				} else if failure == "replacement" {
					replacement, err = m.ConnectSession(ctx, p, f.Secret())
					if err != nil {
						t.Fatal(err)
					}
				}
				var out contract.SchemaDesignOutcome
				select {
				case out = <-done:
				case <-time.After(15 * time.Second):
					t.Fatal("original schema executor did not acknowledge")
				}
				if out.State != "uncertain" || out.Verified || out.Actual != nil || out.Error == nil || out.Receipt == nil || out.Receipt.Original.Target != target || out.Receipt.State != "uncertain" || !reflect.DeepEqual(out.Receipt.Statements, []string{command}) {
					t.Fatal("public unknown receipt changed original identity or outcome", out)
				}
				unknown := out.Clone()
				if retry := execute(ctx); retry.State != "not_executed" || retry.Error == nil || gate.Calls() != 1 {
					t.Fatal("original unknown schema replayed", retry)
				}
				gate.Resume()
				actualRows := run("SHOW TABLES")
				found := false
				for _, row := range actualRows.Rows {
					found = found || len(row) > 0 && row[0] == table
				}
				if found != (operation != "drop") {
					t.Fatal("independent native table existence differs from dispatched effect")
				}
				var actual contract.SQLResult
				if found {
					actual = run("DESCRIBE " + table)
					columns := strings.Join(actual.Columns, ",")
					if !strings.Contains(columns, "Field") {
						t.Fatal("incomplete original native description")
					}
					want := map[string]int{"create": 2, "add_column": 4, "drop_column": 2, "truncate": 3}[operation]
					if len(actual.Rows) != want {
						t.Fatal("independent native columns differ", actual.Rows)
					}
					if operation == "truncate" && len(run("SELECT id FROM "+table).Rows) != 0 {
						t.Fatal("original truncate did not empty the table")
					}
				}
				if failure != "replacement" {
					fresh, e := ops.Snapshot(ctx, target)
					if e != nil || fresh.Target != target || fresh.Schema.Exists != found || !reflect.DeepEqual(lease.OriginalOutcome(), &unknown) {
						t.Fatal("later snapshot repaired original outcome", e)
					}
					if retry := execute(ctx); !errors.Is(retry.Error, contract.ErrSchemaCommitUncertain) || gate.Calls() != 1 {
						t.Fatal("readback enabled unknown replay", retry)
					}
					replacement, err = m.ConnectSession(ctx, p, f.Secret())
					if err != nil {
						t.Fatal(err)
					}
				}
				if replacement.Generation() <= target.Generation || !m.IsConnected(p.ID) || m.Generation(control.ProfileID()) != control.Generation() || !m.IsConnected(control.ProfileID()) {
					t.Fatal("replacement or sibling identity changed")
				}
				if retry := execute(ctx); !errors.Is(retry.Error, contract.ErrRevoked) || gate.Calls() != 1 {
					t.Fatal("old public document reached replacement", retry)
				}
				freshTarget := target
				freshTarget.Generation = replacement.Generation()
				fresh, err := replacement.(contract.SchemaDesignDocumentsProvider).ReserveSchemaDesignDocument(contract.SchemaDesignDocumentRequest{DocumentID: "recovered-schema93", Target: freshTarget})
				if err != nil {
					t.Fatal(err)
				}
				defer fresh.Close()
				recovered, err := fresh.Operations().Snapshot(ctx, freshTarget)
				if err != nil || recovered.Target != freshTarget || recovered.Schema.Exists != found || fresh.OriginalOutcome() != nil || gate.Calls() != 1 {
					t.Fatal("explicit recovery wrote or retained foreign original outcome", err)
				}
				evidence = append(evidence, map[string]any{"operation": operation, "failure": failure, "original": unknown, "actual": actual, "recovered": recovered, "native_dispatches": gate.Calls(), "sibling_generation": control.Generation()})
			})
		}
	}
	f.Evidence(t, "public-schema-recovery.json", evidence)
}
