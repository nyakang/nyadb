package db2

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
)

// This test only targets a disposable NYADBIT instance on the local loopback.
func TestDB2ManagedDriverMetadataQueryAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_DB2_IT") != "1" {
		t.Skip("requires an isolated Db2 LUW fixture and verified agent package")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	secret, err := os.ReadFile(os.Getenv("NYADB_DB2_PASSWORD_FILE"))
	if err != nil {
		t.Fatal("missing fixture password file")
	}
	password := strings.TrimSpace(string(secret))
	if password == "" {
		t.Fatal("empty fixture password")
	}
	store, err := driverstore.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	packageFile, err := os.Open(os.Getenv("NYADB_DB2_PACKAGE"))
	if err != nil {
		t.Fatal(err)
	}
	defer packageFile.Close()
	digest := os.Getenv("NYADB_DB2_SHA256")
	manifest, err := store.Install(ctx, packageFile, digest)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := store.RemovePinned(context.Background(), "db2", manifest.Version, digest); e != nil {
			t.Error("package still in use after close", e)
		}
	}()
	p := Provider{Store: store}
	cfg := connections.DB2ManagedConfig{Host: "127.0.0.1", Database: "NYADBIT", Username: "db2inst1", DriverVersion: manifest.Version, DriverSHA256: digest, QueryTimeoutSeconds: 15}
	var remote *agentbridge.RemoteError
	if wrong, e := p.OpenManaged(ctx, 1, cfg, password+"-invalid"); e == nil {
		wrong.Close()
		t.Fatal("accepted incorrect password")
	} else if strings.Contains(e.Error(), password) {
		t.Fatal("unsanitized authentication failure")
	} else if !errors.As(e, &remote) {
		t.Fatal("expected original Db2 rejection", e)
	}
	open := func() *Session {
		t.Helper()
		s, e := p.OpenManaged(ctx, 1, cfg, password)
		if e != nil {
			t.Fatal("open", e)
		}
		return s
	}
	s := open()
	defer s.Close()
	if err := store.RemovePinned(ctx, "db2", cfg.DriverVersion, digest); !errors.Is(err, driverstore.ErrBusy) {
		t.Fatal("in-use package", err)
	}
	reserve := func(s *Session, id uint64) contract.QueryLease {
		t.Helper()
		q, e := s.ReserveQuery(id)
		if e != nil {
			t.Fatal(e)
		}
		if e = q.Preconnect(ctx); e != nil {
			q.Release()
			t.Fatal("preconnect", e)
		}
		return q
	}
	q := reserve(s, 1)
	defer q.Release()
	other := reserve(s, 2)
	defer other.Release()
	run := func(lease contract.QueryLease, sql string) contract.SQLResult {
		t.Helper()
		result, e := lease.Execute(ctx, "", sql)
		if e != nil {
			t.Fatalf("execute %q: %v", sql, e)
		}
		return result
	}
	scalar := func(lease contract.QueryLease, sql string) string {
		t.Helper()
		result := run(lease, sql)
		if len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || len(result.Sets[0].Rows[0]) != 1 {
			t.Fatal("expected a single row", sql)
		}
		return strings.TrimSpace(result.Sets[0].Rows[0][0].Text)
	}
	schema := fmt.Sprintf("NYA%d", time.Now().UnixNano())
	run(q, "CREATE SCHEMA "+schema)
	// Cleanup gets a new handle even if the original session was revoked.
	var created []string
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), time.Minute)
		defer cleanupCancel()
		cleanup, err := p.OpenManaged(cleanupCtx, 1, cfg, password)
		if err != nil {
			t.Fatal("cleanup open", err)
		}
		defer cleanup.Close()
		lease, err := cleanup.ReserveQuery(1)
		if err != nil {
			t.Fatal(err)
		}
		defer lease.Release()
		for i := len(created) - 1; i >= 0; i-- {
			if _, e := lease.Execute(cleanupCtx, "", "DROP "+created[i]); e != nil {
				t.Error("cleanup", e)
			}
		}
		if _, err := lease.Execute(cleanupCtx, "", "DROP SCHEMA "+schema+" RESTRICT"); err != nil {
			t.Error("cleanup schema", err)
		}
	}()
	run(q, "SET CURRENT SCHEMA = "+schema)
	if scalar(q, "VALUES CURRENT SCHEMA") != schema || scalar(other, "VALUES CURRENT SCHEMA") != "DB2INST1" {
		t.Fatal("document schema affinity lost")
	}
	run(q, "CREATE TABLE ITEMS (ID INTEGER NOT NULL PRIMARY KEY, LABEL VARCHAR(80) DEFAULT 'initial', PRICE DECIMAL(12,2))")
	created = append(created, "TABLE "+schema+".ITEMS")
	run(q, "COMMENT ON COLUMN ITEMS.LABEL IS 'item caption'")
	run(q, "CREATE VIEW V_ITEMS AS SELECT ID, LABEL FROM ITEMS")
	created = append(created, "VIEW "+schema+".V_ITEMS")
	run(q, "CREATE PROCEDURE GET_COUNT(OUT N INTEGER) LANGUAGE SQL READS SQL DATA SELECT COUNT(*) INTO N FROM "+schema+".ITEMS")
	created = append(created, "PROCEDURE "+schema+".GET_COUNT")
	r := run(q, "INSERT INTO ITEMS VALUES(1,'semi;colon',12.34); SELECT ID,LABEL,PRICE FROM ITEMS")
	if len(r.Steps) != 2 || len(r.Sets) == 0 {
		t.Fatal("lost statement results")
	}
	rows := r.Sets[len(r.Sets)-1].Rows
	if len(rows) != 1 || len(rows[0]) != 3 || rows[0][0].Kind != contract.Integer || rows[0][1].Text != "semi;colon" || rows[0][2].Kind != contract.Decimal || rows[0][2].Text != "12.34" {
		t.Fatalf("bad scalar projection: %+v", rows)
	}
	namespaces, err := s.Namespaces(ctx)
	if err != nil {
		t.Fatal("namespaces", err)
	}
	n := s.Namespace(schema)
	found := false
	for _, item := range namespaces {
		found = found || item.Ref == n
	}
	if !found {
		t.Fatal("missing namespace")
	}
	items, err := s.Browse(ctx, n)
	if err != nil || len(items) != 3 {
		t.Fatal("browse", items, err)
	}
	for _, item := range items {
		if item.Ref.Namespace() != n {
			t.Fatal("lost namespace")
		}
		if item.Ref.Kind == "procedure" {
			if !strings.Contains(item.Definition, "GET_COUNT") {
				t.Fatal("missing procedure source")
			}
			continue
		}
		meta, err := s.TableMetadata(ctx, item.Ref)
		if err != nil || meta.Object != item.Ref || !strings.Contains(meta.Definition, item.Name) {
			t.Fatal("structure", item.Ref, meta, err)
		}
		if item.Ref.Kind == "table" && (len(meta.Columns) != 3 || meta.Columns[0].Nullable || meta.Columns[0].Key != "PRI" || meta.Columns[1].Comment != "item caption" || meta.Columns[1].Default == nil || len(meta.Indexes) == 0 || !meta.Indexes[0].Unique) {
			t.Fatalf("table information: %+v", meta)
		}
	}
	if _, err = s.Browse(ctx, contract.NamespaceRef{ProfileID: 99, Catalog: n.Catalog, Schema: n.Schema}); !errors.Is(err, connections.ErrInvalid) {
		t.Fatal("foreign profile", err)
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err = q.Execute(canceled, "", "DELETE FROM ITEMS"); !errors.Is(err, context.Canceled) {
		t.Fatal("pre-dispatch cancellation", err)
	}
	run(q, "UPDATE ITEMS SET LABEL='saved' WHERE ID=1")
	failed, e := q.Execute(ctx, "", "SELECT * FROM ABSENT_TABLE; DELETE FROM ITEMS")
	if e == nil || len(failed.Steps) != 2 || failed.Steps[1].State != "not_started" {
		t.Fatal("lost failure boundary", e, failed.Steps)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Execute(ctx, "", "DELETE FROM ITEMS"); err == nil {
		t.Fatal("revoked lease executed")
	}
	recovered := open()
	defer recovered.Close()
	fresh := reserve(recovered, 3)
	defer fresh.Release()
	if scalar(fresh, "SELECT LABEL FROM "+schema+".ITEMS") != "saved" {
		t.Fatal("recovery lost committed data or replayed SQL")
	}
}
