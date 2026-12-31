package db2

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func verifySequences(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	run := func(sql string) contract.SQLResult {
		t.Helper()
		r, err := q.Execute(ctx, "", sql)
		if err != nil {
			t.Fatal("sequence fixture", sql, err)
		}
		return r
	}
	read := func(name string) contract.DBObject {
		t.Helper()
		items, err := s.Browse(ctx, n)
		if err != nil {
			t.Fatal("sequence lookup", err)
		}
		for _, o := range items {
			if o.Ref == n.Object("sequence", name) && o.Sequence != nil && o.Kind == "序列" && !o.Sequence.DefinitionFromServer {
				return o
			}
		}
		t.Fatal("missing sequence", name)
		return contract.DBObject{}
	}
	// AUTO_IDS already owns an implicit generator in this private schema.
	initial, err := s.Browse(ctx, n)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range initial {
		if o.Ref.Kind == "sequence" {
			t.Fatal("identity generator exposed as standalone sequence")
		}
	}
	verify := func(name, sql, start string) contract.DBObject {
		t.Helper()
		target := qualified(n.Object("sequence", name))
		run("CREATE SEQUENCE " + target + " " + sql)
		defer run("DROP SEQUENCE " + target)
		o := read(name)
		if _, err := s.TableMetadata(ctx, o.Ref); !errors.Is(err, contract.ErrUnsupported) {
			t.Fatal("sequence accepted as table")
		}
		r := run("SELECT RTRIM(VARCHAR(NEXTCACHEFIRSTVALUE),'.') FROM SYSCAT.SEQUENCES WHERE SEQSCHEMA=" + literal(n.Schema) + " AND SEQNAME=" + literal(name))
		if r.Sets[0].Rows[0][0].Text != start {
			t.Fatal("counter advanced")
		}
		copyTarget := qualified(n.Object("sequence", "SEQ_COPY"))
		run(strings.Replace(o.Definition, target, copyTarget, 1))
		defer run("DROP SEQUENCE " + copyTarget)
		clone := read("SEQ_COPY")
		if *clone.Sequence != *o.Sequence || clone.Definition != strings.Replace(o.Definition, target, copyTarget, 1) {
			t.Fatal("sequence round trip", o.Definition, clone.Definition)
		}
		return o
	}
	normal := verify("DOWN", "AS SMALLINT START WITH 77 INCREMENT BY -3 MINVALUE -299 MAXVALUE 87 CYCLE CACHE 5 ORDER", "77")
	if *normal.Sequence != (contract.SequenceInfo{DataType: "SMALLINT", Start: 77, Increment: -3, Min: -299, Max: 87, Cache: 5, Cycle: true}) || !strings.HasSuffix(normal.Definition, "\n ORDER;") {
		t.Fatal("lost ordered sequence")
	}
	wide := verify("WIDE", "AS DECIMAL(31,0) START WITH 9223372036854775817 INCREMENT BY 7 MINVALUE 1 MAXVALUE 10000000000000000000000 NO CYCLE NO CACHE NO ORDER", "9223372036854775817")
	if wide.Sequence.DataType != "DECIMAL(31,0)" || wide.Sequence.WideStart != "9223372036854775817" || wide.Sequence.WideMax != "10000000000000000000000" || !strings.HasSuffix(wide.Definition, "NO CYCLE\n NO CACHE\n NO ORDER;") {
		t.Fatal("lost wide sequence")
	}
}
