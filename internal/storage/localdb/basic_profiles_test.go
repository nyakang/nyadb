package localdb

import (
	"context"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestBasicProfileStorageAndRestart(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []connections.Kind{connections.Ignite, connections.Ignite3, connections.Hive, connections.Spark, connections.Kyuubi, connections.Impala, connections.NebulaGraph, connections.Exasol} {
		t.Run(string(kind), func(t *testing.T) {
			store, path, db := openStore(t)
			p, err := connections.Defaults(kind)
			if err != nil {
				t.Fatal(err)
			}
			p.Name = string(kind)
			p, err = store.Create(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			p.Host, p.Database, p.TLSMode = "node.example", "test_space", "verify-full"
			if _, err := store.Update(ctx, p); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db, err = Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			store = NewProfileStore(db)
			got, err := store.Get(ctx, p.ID)
			if err != nil || got.Kind != kind || got.Database != p.Database || got.TLSMode != p.TLSMode || got.Host != p.Host || got.Port != p.Port {
				t.Fatalf("profile after restart: %+v %v", got, err)
			}
			valid, err := encodeProfileOptions(p)
			if err != nil {
				t.Fatal(err)
			}
			for _, bad := range []string{"", valid + valid, strings.Replace(valid, "1", "2", 1), strings.Replace(valid, string(kind), "other", 1), strings.Replace(valid, "{", `{"Kind":"bad",`, 1), strings.Replace(valid, "{", `{"redis":null,`, 1), strings.Replace(valid, "{", `{"extra":true,`, 1)} {
				if _, err := db.Exec("UPDATE connection_profiles SET mysql_advanced_json=? WHERE id=?", bad, p.ID); err != nil {
					t.Fatal(err)
				}
				if _, err := store.Get(ctx, p.ID); err == nil {
					t.Errorf("accepted corrupt options %s", bad)
				}
			}
		})
	}
}

func TestSavedAliasNormalizesOnlyAfterEnvelopeMatches(t *testing.T) {
	ctx := context.Background()
	for alias, kind := range map[string]connections.Kind{"postgres": connections.PostgreSQL, "nebula": connections.NebulaGraph} {
		t.Run(alias, func(t *testing.T) {
			store, _, db := openStore(t)
			p, _ := connections.Defaults(kind)
			p.Name = alias
			if kind == connections.PostgreSQL {
				p.PostgreSQLOptions.DefaultSchema = "analytics"
			}
			p, err := store.Create(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := encodeProfileOptions(p)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("UPDATE connection_profiles SET kind=? WHERE id=?", alias, p.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Get(ctx, p.ID); err == nil {
				t.Fatal("accepted mismatched envelope")
			}
			legacy := strings.Replace(raw, `"kind":"`+string(kind)+`"`, `"kind":"`+alias+`"`, 1)
			if _, err := db.Exec("UPDATE connection_profiles SET mysql_advanced_json=? WHERE id=?", legacy, p.ID); err != nil {
				t.Fatal(err)
			}
			got, err := store.Get(ctx, p.ID)
			if err != nil || got.Kind != kind || got.ID != p.ID || got.PostgreSQLOptions != p.PostgreSQLOptions {
				t.Fatalf("lost alias profile: %+v %v", got, err)
			}
			if _, err := store.Update(ctx, got); err != nil {
				t.Fatal(err)
			}
			var saved string
			if err := db.QueryRow("SELECT mysql_advanced_json FROM connection_profiles WHERE id=?", p.ID).Scan(&saved); err != nil || saved != raw {
				t.Fatal("canonical rewrite", err)
			}
		})
	}
}
