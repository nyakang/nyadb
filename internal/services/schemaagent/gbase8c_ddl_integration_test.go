package schemaagent

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func verifyGBase8cDDL(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	run := func(sql string) {
		t.Helper()
		if _, err := q.Execute(ctx, n.Schema, sql); err != nil {
			t.Fatal(sql, err)
		}
	}
	name := fmt.Sprintf("nyaddl%d", time.Now().UnixNano())
	target := n.Schema + "." + name
	run("CREATE TABLE " + target + " (id integer primary key, label varchar(60),enabled integer, CONSTRAINT fk_owner FOREIGN KEY(enabled) REFERENCES " + target + "(id) ON UPDATE CASCADE ON DELETE SET NULL)")
	defer run("DROP TABLE IF EXISTS " + target)
	run("CREATE UNIQUE INDEX " + name + "a ON " + target + " (enabled DESC,id ASC)")
	run("CREATE INDEX " + name + "b ON " + target + " (lower(label))")
	read := func() *contract.TableStructure {
		t.Helper()
		meta, err := s.TableMetadata(ctx, n.Object("table", name))
		if err != nil {
			t.Fatal(err)
		}
		return meta
	}
	source := read()
	run("DROP TABLE " + target)
	run(source.Definition)
	rebuilt := read()
	if !reflect.DeepEqual(source.Indexes, rebuilt.Indexes) || !reflect.DeepEqual(source.ForeignKeys, rebuilt.ForeignKeys) || !reflect.DeepEqual(source.Columns, rebuilt.Columns) {
		t.Fatal("reconstructed table", rebuilt)
	}
}
