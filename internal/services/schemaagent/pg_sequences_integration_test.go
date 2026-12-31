package schemaagent

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func verifyPGSequences(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	run := func(sql string) contract.SQLResult {
		t.Helper()
		r, err := q.Execute(ctx, n.Schema, sql)
		if err != nil {
			t.Fatal("sequence statement", sql, err)
		}
		return r
	}
	read := func(name string) contract.DBObject {
		t.Helper()
		entries, err := s.Browse(ctx, n)
		if err != nil {
			t.Fatal("sequence browsing", err)
		}
		for _, e := range entries {
			if e.Ref == n.Object("sequence", name) && e.Kind == "序列" && e.Name == name && e.Sequence != nil && !e.Sequence.DefinitionFromServer {
				return e
			}
		}
		t.Fatal("missing sequence", name)
		return contract.DBObject{}
	}
	base := fmt.Sprintf("nyasequence%d", time.Now().UnixNano())
	verify := func(suffix, keyword, start string) contract.DBObject {
		t.Helper()
		name := base + suffix
		target := quote(n.Schema) + "." + quote(name)
		o := read(name)
		if _, err := s.TableMetadata(ctx, o.Ref); err == nil {
			t.Fatal("opened sequence as table")
		}
		// Recreate the displayed settings on a second object and compare every field.
		copyName := name + "copy"
		copyTarget := quote(n.Schema) + "." + quote(copyName)
		run(strings.Replace(o.Definition, target, copyTarget, 1))
		defer run("DROP " + keyword + " " + copyTarget)
		if *read(copyName).Sequence != *o.Sequence {
			t.Fatal("sequence parameters changed in reconstructed SQL")
		}
		r := run("SELECT CASE WHEN is_called THEN 'advanced' ELSE last_value::text END FROM " + target)
		if len(r.Sets) != 1 || len(r.Sets[0].Rows) != 1 || r.Sets[0].Rows[0][0].Text != start {
			t.Fatal("sequence advanced")
		}
		return o
	}
	typ, as := "bigint", ""
	if s.desc.Kind == connections.HighGo {
		typ, as = "smallint", "AS smallint "
	}
	if s.desc.Kind == connections.GBase8c {
		typ = "int16"
	}
	target := quote(n.Schema) + "." + quote(base)
	run("CREATE SEQUENCE " + target + " " + as + "INCREMENT BY -3 MINVALUE -299 MAXVALUE 87 START WITH 77 CACHE 5 CYCLE")
	defer run("DROP SEQUENCE " + target)
	o := verify("", "SEQUENCE", "77")
	if *o.Sequence != (contract.SequenceInfo{DataType: typ, Start: 77, Increment: -3, Min: -299, Max: 87, Cache: 5, Cycle: true}) {
		t.Fatal("descending sequence", *o.Sequence)
	}
	run("ALTER SEQUENCE " + target + " INCREMENT BY -7 CACHE 9 NO CYCLE")
	changed := read(base)
	if changed.Sequence.Increment != -7 || changed.Sequence.Cache != 9 || changed.Sequence.Cycle || o.Sequence.Increment != -3 || !strings.Contains(changed.Definition, "NO CYCLE") {
		t.Fatal("stale sequence metadata")
	}
	if s.desc.Kind != connections.HighGo {
		wide := quote(n.Schema) + "." + quote(base+"wide")
		run("CREATE LARGE SEQUENCE " + wide + " INCREMENT BY 7 MINVALUE 1 MAXVALUE 10000000000000000000000 START WITH 9223372036854775817 CACHE 3 CYCLE")
		defer run("DROP LARGE SEQUENCE " + wide)
		large := verify("wide", "LARGE SEQUENCE", "9223372036854775817")
		if large.Sequence.WideStart != "9223372036854775817" || large.Sequence.WideMax != "10000000000000000000000" || large.Sequence.Increment != 7 || !strings.HasPrefix(large.Definition, "CREATE LARGE SEQUENCE ") {
			t.Fatal("lost wide sequence settings")
		}
	}
}
