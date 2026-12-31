package schemaagent

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func verifyHighGoRoutines(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	run := func(sql string) {
		t.Helper()
		if _, err := q.Execute(ctx, n.Schema, sql); err != nil {
			t.Fatal("routine fixture", err)
		}
	}
	name := fmt.Sprintf("nyaroutine%d", time.Now().UnixNano())
	target := quote(n.Schema) + "." + quote(name)
	run("CREATE FUNCTION " + target + "(a integer) RETURNS integer LANGUAGE SQL AS $$ SELECT a+11 $$")
	defer run("DROP FUNCTION " + target + "(integer)")
	run("CREATE FUNCTION " + target + "(a text) RETURNS text LANGUAGE SQL AS $$ SELECT a || '输入' $$")
	defer run("DROP FUNCTION " + target + "(text)")
	run("CREATE PROCEDURE " + target + "(a bigint) LANGUAGE plpgsql AS $$ BEGIN PERFORM a; END $$")
	defer run("DROP PROCEDURE " + target + "(bigint)")
	read := func() map[contract.ObjectRef]string {
		entries, err := s.Browse(ctx, n)
		if err != nil {
			t.Fatal(err)
		}
		found := map[contract.ObjectRef]string{}
		for _, e := range entries {
			if !strings.HasPrefix(e.Name, name+"(") {
				continue
			}
			if e.Ref.Namespace() != n || e.Ref.Name != e.Name || found[e.Ref] != "" {
				t.Fatal("ambiguous routine")
			}
			found[e.Ref] = e.Definition
		}
		return found
	}
	integer := n.Object("function", name+"(integer)")
	text := n.Object("function", name+"(text)")
	proc := n.Object("procedure", name+"(bigint)")
	before := read()
	if len(before) != 3 || !strings.Contains(before[integer], "a+11") || !strings.Contains(before[text], "输入") || !strings.Contains(before[proc], "PERFORM a") {
		t.Fatal("routine signatures or definitions")
	}
	run("CREATE OR REPLACE FUNCTION " + target + "(a integer) RETURNS integer LANGUAGE SQL AS $$ SELECT a+22 $$")
	after := read()
	if !strings.Contains(after[integer], "a+22") || before[text] != after[text] || before[proc] != after[proc] {
		t.Fatal("changed wrong overload")
	}
	if _, err := s.TableMetadata(ctx, integer); err == nil {
		t.Fatal("routine opened as table")
	}
}
