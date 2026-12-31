package dremio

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

func TestDremioSessions(t *testing.T) {
	if os.Getenv("NYADB_DREMIO_IT") != "1" {
		t.Skip("requires disposable Dremio OSS 26.0.5 and two JDBC packages")
	}
	fixture := os.Getenv("NYADB_DREMIO_FIXTURE")
	pw, err := os.ReadFile(filepath.Join(fixture, "password"))
	if err != nil || strings.TrimSpace(string(pw)) == "" {
		t.Fatal("missing fixture credential")
	}
	for _, tc := range []struct{ mode, url string }{
		{connections.DremioLegacy, "jdbc:dremio:direct=127.0.0.1:31010"},
		{connections.DremioFlight, "jdbc:arrow-flight-sql://127.0.0.1:32010/?useEncryption=false"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
			defer cancel()
			draft, err := connections.ParseURI(tc.url)
			if err != nil {
				t.Fatal(err)
			}
			v := draft.Profile
			v.ID, v.Username = 312, "nyaworkbench"
			dir := t.TempDir()
			store, err := driverstore.New(dir)
			if err != nil {
				t.Fatal(err)
			}
			pin, err := store.Import(ctx, driverstore.Product{Key: "dremio", Runtime: "java", MainClass: "app.dbx.jdbc.DbxJdbcPlugin"}, filepath.Join(fixture, tc.mode+".zip"))
			if err != nil {
				t.Fatal(err)
			}
			a := &v.DremioOptions
			a.DriverVersion, a.DriverSHA256, a.DriverDirectory = pin.Version, pin.SHA256, dir
			a.ConnectTimeoutSeconds, a.QueryTimeoutSeconds = 180, 30
			session, err := (Provider{}).Open(ctx, v, strings.TrimSpace(string(pw)))
			if err != nil {
				t.Fatal("open", err)
			}
			defer session.Close()
			s := session.(*Session)
			names, err := s.Namespaces(ctx)
			if err != nil {
				t.Fatal("schemas", err)
			}
			seen := map[contract.NamespaceRef]bool{}
			for _, n := range names {
				seen[n.Ref] = true
			}
			n := s.Namespace("$scratch")
			if !seen[n] || !seen[s.Namespace("sys")] {
				t.Fatal("missing schemas")
			}
			wrong := n
			wrong.ProfileID++
			if _, err = s.Browse(ctx, wrong); !errors.Is(err, connections.ErrInvalid) {
				t.Fatal("foreign schema")
			}
			reserve := func(doc uint64) contract.QueryLease {
				q, e := s.ReserveQuery(doc)
				if e != nil {
					t.Fatal(e)
				}
				return q
			}
			q, other := reserve(1), reserve(2)
			defer q.Release()
			defer other.Release()
			if err = q.Preconnect(ctx); err != nil {
				t.Fatal("preconnect", err)
			}
			name := fmt.Sprintf("nyadb_%d", time.Now().UnixNano())
			target := quote(n.Schema) + "." + quote(name)
			ddl := "CREATE TABLE " + target + " AS SELECT 1 AS id, CAST(NULL AS VARCHAR) AS label UNION ALL SELECT 2, CAST('ok' AS VARCHAR)"
			created, err := q.Execute(ctx, n.Schema, ddl)
			if err != nil || len(created.Steps) != 1 || created.Steps[0].State != "completed" {
				t.Fatal("create", err)
			}
			defer func() {
				if _, e := other.Execute(ctx, n.Schema, "DROP TABLE "+target); e != nil {
					t.Error("cleanup", name, e)
				}
			}()
			// Dremio promotes a scratch Parquet directory to a catalog dataset
			// on its first explicit read. CTAS alone is absent from SHOW TABLES.
			if _, err = q.Execute(ctx, "", "SELECT * FROM "+target+" LIMIT 1"); err != nil {
				t.Fatal("promote", err)
			}
			o := n.Object("table", name)
			meta, err := s.TableMetadata(ctx, o)
			if err != nil || meta.Object != o || meta.Editable || len(meta.Columns) != 2 || meta.Columns[0].Name != "id" || meta.Columns[1].Name != "label" || !meta.Columns[1].Nullable {
				t.Fatal("structure", err)
			}
			result, err := other.Execute(ctx, "sys", `SELECT "version" FROM "version"`)
			if err != nil || len(result.Sets[0].Rows) != 1 || !strings.Contains(result.Sets[0].Rows[0][0].Text, "26.0.5") {
				t.Fatal("second document", err)
			}
			source := "\ufeffSELECT SESSION_USER; SELECT * FROM " + quote(name) + " ORDER BY id LIMIT 1 OFFSET 1"
			result, err = q.(contract.QueryFileLease).ExecuteFile(ctx, "", strings.NewReader(source))
			if err != nil || len(result.Sets) != 2 || result.Sets[0].Rows[0][0].Text != "nyaworkbench" || result.Sets[1].Rows[0][1].Text != "ok" || result.NativeJSON == "" {
				t.Fatal("file", err)
			}
			streamed := 0
			result, err = q.ExecuteStream(ctx, n.Schema, "SELECT * FROM "+target+" ORDER BY id", func(i int, cols []contract.Column, row []contract.Cell) error {
				streamed++
				cols[0].Name, row[0].Text = "mutated", "mutated"
				return nil
			})
			if err != nil || streamed != 2 || result.Sets[0].Columns[0].Name != "id" || result.Sets[0].Rows[0][0].Text != "1" || result.Sets[0].Rows[0][1].Kind != contract.Null {
				t.Fatal("stream", err)
			}
			if _, err = q.Execute(ctx, n.Schema, "DROP TABLE "+target+";SELECT '"); !errors.Is(err, connections.ErrInvalid) {
				t.Fatal("script not preflighted")
			}
			failed, err := q.Execute(ctx, "", "SELECT * FROM "+quote(name+"_absent")+"; DROP TABLE "+target)
			if !errors.Is(err, contract.ErrSQLSessionLost) || len(failed.Steps) != 1 || failed.Steps[0].State != "unknown" || failed.NativeJSON != "" {
				t.Fatal("unconfirmed statement", err)
			}
			if _, err = q.Execute(ctx, "", "SELECT 1"); !errors.Is(err, contract.ErrSQLSessionLost) {
				t.Fatal("automatic retry")
			}
			replacement, err := q.Replace()
			if err != nil {
				t.Fatal(err)
			}
			defer replacement.Release()
			result, err = replacement.Execute(ctx, n.Schema, "SELECT COUNT(*) FROM "+quote(name))
			if err != nil || result.Sets[0].Rows[0][0].Text != "2" {
				t.Fatal("explicit recovery", err)
			}
			if _, err = q.Execute(ctx, "", "SELECT 1"); !errors.Is(err, contract.ErrRevoked) {
				t.Fatal("stale lease")
			}
		})
	}
}
