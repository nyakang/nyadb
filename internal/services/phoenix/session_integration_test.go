package phoenix

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
)

func TestPhoenixSessions(t *testing.T) {
	if os.Getenv("NYADB_PHOENIX_IT") != "1" {
		t.Skip("requires an isolated Phoenix HBase fixture and Query Server")
	}
	dir := os.Getenv("NYADB_PHOENIX_FIXTURE")
	for _, tc := range []struct{ mode, url string }{
		{connections.PhoenixQueryServer, "jdbc:phoenix:thin:url=http://127.0.0.1:8765;serialization=PROTOBUF"},
		{connections.PhoenixDirect, "jdbc:phoenix:127.0.0.1:2181:/hbase"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 9*time.Minute)
			defer cancel()
			imported, err := connections.ParseURI(tc.url)
			if err != nil {
				t.Fatal(err)
			}
			p := imported.Profile
			p.ID = 71
			root := t.TempDir()
			store, err := driverstore.New(root)
			if err != nil {
				t.Fatal(err)
			}
			pin, err := store.Import(ctx, driverstore.Product{Key: "phoenix", Runtime: "java", MainClass: "app.dbx.jdbc.DbxJdbcPlugin"}, filepath.Join(dir, tc.mode+".zip"))
			if err != nil {
				t.Fatal(err)
			}
			a := &p.PhoenixOptions
			a.DriverDirectory, a.DriverVersion, a.DriverSHA256 = root, pin.Version, pin.SHA256
			a.QueryTimeoutSeconds = 60
			raw, err := (Provider{}).Open(ctx, p, "")
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			s := raw.(*Session)
			q, err := s.ReserveQuery(1)
			if err != nil {
				t.Fatal(err)
			}
			defer q.Release()
			exec := func(schema, sql string) contract.SQLResult {
				t.Helper()
				r, e := q.Execute(ctx, schema, sql)
				if e != nil || r.NativeJSON == "" {
					t.Fatal(sql, e)
				}
				return r
			}
			name := fmt.Sprintf("NYA%d", time.Now().UnixNano())
			def := "D" + name
			target := "NYADB." + name
			exec(defaultLabel, "CREATE TABLE "+def+" (ID INTEGER NOT NULL PRIMARY KEY)")
			defer exec("", "DROP TABLE IF EXISTS NYADB."+name)
			// Cleanup uses a separate physical context so it cannot inherit NYADB.
			defer func() {
				if _, e := s.Read(ctx, "DROP TABLE "+def); e != nil {
					t.Error("default cleanup", e)
				}
			}()
			exec("", "CREATE TABLE "+target+" (ID INTEGER NOT NULL PRIMARY KEY, LABEL VARCHAR)")
			names, e := s.Namespaces(ctx)
			if e != nil {
				t.Fatal(e)
			}
			labels := map[string]contract.NamespaceRef{}
			for _, n := range names {
				labels[n.Label] = n.Ref
			}
			if labels[defaultLabel].Schema != "" || labels[defaultLabel].ProfileID != p.ID || labels["NYADB"] != s.Namespace("NYADB") {
				t.Fatal("namespace identity")
			}
			table := s.Namespace("NYADB").Object("table", name)
			for _, o := range []contract.ObjectRef{table, s.Namespace(defaultLabel).Object("table", def)} {
				meta, e := s.TableMetadata(ctx, o)
				if e != nil || meta.Object != o || len(meta.Columns) < 1 || meta.Columns[0].Key != "PRI" || meta.Columns[0].Name != "ID" || meta.Editable {
					t.Fatal("metadata", o, e)
				}
			}
			reads := s.DataReads()
			exec(defaultLabel, "UPSERT INTO "+def+" VALUES (9)")
			page, e := reads.AdvancedLoader(ctx, p.ID, defaultLabel, def, contract.DataOptions{Limit: 1, Object: s.Namespace(defaultLabel).Object("table", def)})
			if e != nil || page.Database != defaultLabel || page.Object.Schema != "" || len(page.Rows) != 1 || page.Rows[0][0].Text != "9" {
				t.Fatal("default page", e)
			}
			wrong := table
			wrong.ProfileID++
			if _, e := s.TableMetadata(ctx, wrong); !errors.Is(e, connections.ErrInvalid) {
				t.Fatal("accepted foreign profile")
			}
			result, e := q.(contract.QueryFileLease).ExecuteFile(ctx, "NYADB", strings.NewReader("UPSERT INTO "+name+" VALUES(1,'你好'); UPSERT INTO "+name+" VALUES(2,NULL); SELECT * FROM "+name+" ORDER BY ID"))
			if e != nil || len(result.Sets) != 3 || result.AffectedRows != 2 || len(result.Sets[2].Rows) != 2 || result.Sets[2].Rows[0][1].Text != "你好" || result.Sets[2].Rows[1][1].Kind != contract.Null {
				t.Fatal("batch", e)
			}
			if _, e = q.Execute(ctx, defaultLabel, "SELECT * FROM "+name); !errors.Is(e, contract.ErrUnsupported) {
				t.Fatal("cross-schema execution")
			}
			opt := contract.DataOptions{Object: table, Limit: 1, SortColumn: "ID"}
			page, e = reads.AdvancedLoader(ctx, p.ID, "NYADB", name, opt)
			if e != nil || page.Editable == nil || *page.Editable || !page.HasMore || len(page.Rows) != 1 || page.Rows[0][1].Text != "你好" {
				t.Fatal("first page", e)
			}
			opt.Offset = 1
			page, e = reads.AdvancedLoader(ctx, p.ID, "NYADB", name, opt)
			if e != nil || page.HasMore || len(page.Rows) != 1 || !page.Rows[0][1].Null {
				t.Fatal("offset", e)
			}
			opt.Offset, opt.FilterColumn, opt.FilterMode, opt.FilterValue = 0, "LABEL", "equal", "你好"
			page, e = reads.AdvancedLoader(ctx, p.ID, "NYADB", name, opt)
			if e != nil || page.HasMore || len(page.Rows) != 1 || page.Rows[0][0].Text != "1" {
				t.Fatal("filter", e)
			}
			if count, e := reads.Count(ctx, p.ID, "NYADB", name); e != nil || count != 2 {
				t.Fatal("count", e)
			}
			bad, e := q.Execute(ctx, "NYADB", "SELECT * FROM "+name+"MISSING; DELETE FROM "+name)
			if e == nil || len(bad.Steps) != 1 || bad.NativeJSON != "" {
				t.Fatal("batch continued after error")
			}
			if got := exec("NYADB", "SELECT COUNT(*) FROM "+name); got.Rows[0][0] != "2" {
				t.Fatal("unexpected replay")
			}
		})
	}
}
