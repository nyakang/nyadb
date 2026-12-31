package schemaagent

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/testsupport/routinefixture"
)

func verifyPGRoutines(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	run := func(sql string) {
		t.Helper()
		if _, err := q.Execute(ctx, n.Schema, sql); err != nil {
			t.Fatal("routine fixture", err)
		}
	}
	name := fmt.Sprintf("nyaroutine%d", time.Now().UnixNano())
	routines := routinefixture.Programs(s.desc.Kind, s.mode, n.Schema, name, "")
	for _, r := range routines {
		run(r.Create)
		defer run(r.Drop)
	}
	read := func() map[contract.ObjectRef]string {
		entries, err := s.Browse(ctx, n)
		if err != nil {
			t.Fatal(err)
		}
		found := map[contract.ObjectRef]string{}
		for _, e := range entries {
			if !strings.HasPrefix(e.Name, name) {
				continue
			}
			if e.Ref.Namespace() != n || e.Ref.Name != e.Name || found[e.Ref] != "" {
				t.Fatal("ambiguous routine")
			}
			found[e.Ref] = e.Definition
		}
		return found
	}
	before := read()
	if len(before) != 3 {
		t.Fatal("expected three distinct routine signatures")
	}
	for _, r := range routines {
		if !strings.Contains(before[n.Object(r.Kind, r.Name)], r.Fragment) {
			t.Fatal("unexpected definition for", r.Name)
		}
	}
	replace := strings.Replace(routines[0].Create, "CREATE FUNCTION", "CREATE OR REPLACE FUNCTION", 1)
	run(strings.Replace(replace, "a+11", "a+22", 1))
	after := read()
	integer := n.Object("function", routines[0].Name)
	for ref, def := range before {
		if ref == integer {
			def = strings.Replace(def, "a+11", "a+22", 1)
		}
		if after[ref] != def {
			t.Fatal("unexpected definition after replacement", ref.Name)
		}
	}
	if _, err := s.TableMetadata(ctx, integer); err == nil {
		t.Fatal("routine opened as table")
	}
}
