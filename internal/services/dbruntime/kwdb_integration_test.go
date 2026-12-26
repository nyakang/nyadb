package dbruntime_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
)

func TestKWDBRuntimeAuthCancellationAndGenerationFixture(t *testing.T) {
	secure := os.Getenv("NYADB_KWDB_SECURE_IT") == "1"
	if !secure && os.Getenv("NYADB_KWDB_IT") != "1" {
		t.Skip("requires explicit disposable KWDB fixture")
	}
	port := os.Getenv("NYADB_KWDB_PORT")
	password := os.Getenv("NYADB_KWDB_PASSWORD")
	if secure {
		port = os.Getenv("NYADB_KWDB_SECURE_PORT")
		password = os.Getenv("NYADB_KWDB_SECURE_PASSWORD")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1024 || n > 65535 {
		t.Fatal("invalid explicit KWDB loopback port")
	}
	if secure && password == "" {
		t.Fatal("secure fixture did not publish a password")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	m := dbruntime.New()
	defer m.Close()
	dbruntime.RegisterBuiltins(m, nil)
	p, err := connections.Defaults(connections.KWDB)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port, p.Database, p.Username = 99231, "KWDB runtime fixture", "127.0.0.1", uint16(n), "defaultdb", "root"
	if secure {
		p.TLSMode = "verify-full"
		p.PostgreSQLOptions.CAFile = os.Getenv("NYADB_KWDB_CERT_DIR") + "/ca.crt"
		p.Username = "nyadb_it"
	}
	if secure {
		bad := p
		bad.ID++
		wrong := password + "-wrong"
		if err := m.Connect(ctx, bad, wrong); err == nil {
			t.Fatal("invalid KWDB password was accepted")
		} else if strings.Contains(err.Error(), wrong) {
			t.Fatal("KWDB authentication error leaked the password")
		}
		if m.IsConnected(bad.ID) {
			t.Fatal("failed KWDB authentication was published")
		}
	}
	if err := m.Connect(ctx, p, password); err != nil {
		t.Fatal(err)
	}
	original, err := m.Session(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if original.Capabilities().Explain || !original.Capabilities().DesignTables || original.Capabilities().Backup || original.Capabilities().Accounts {
		t.Fatal("KWDB exposed unsupported administration", original.Capabilities())
	}
	meta, err := m.Metadata(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	namespaces, err := meta.Namespaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	public := m.Namespace(p.ID, "public")
	found := false
	for _, n := range namespaces {
		if n.Ref == public {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("KWDB public namespace was not published")
	}
	data := m.Data(p.ID)
	if data.AdvancedLoader == nil {
		t.Fatal("KWDB data loader was not published")
	}
	page, err := data.AdvancedLoader(ctx, p.ID, "public", "records", contract.DataOptions{
		Object: public.Object("table", "records"), Limit: 10, UseKeyset: true,
	})
	if err != nil || len(page.Rows) != 2 {
		t.Fatalf("KWDB runtime grid: %v %#v", err, page)
	}
	q, err := contract.Require[contract.QueryProvider](original)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := q.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := lease.Preconnect(ctx); err != nil {
		lease.Release()
		t.Fatal(err)
	}
	short, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	_, err = lease.Execute(short, "public", "SELECT pg_sleep(5)")
	stop()
	lease.Release()
	if err == nil {
		t.Fatalf("KWDB cancellation did not wait for driver acknowledgement: %v", err)
	}
	if err := m.Connect(ctx, p, password); err != nil {
		t.Fatal(err)
	}
	replacement, err := m.Session(p.ID)
	if err != nil || replacement.Generation() <= original.Generation() {
		t.Fatalf("KWDB generation did not increase: %v", err)
	}
	if _, err := data.AdvancedLoader(ctx, p.ID, "public", "records", contract.DataOptions{Object: public.Object("table", "records"), Limit: 10}); !errors.Is(err, contract.ErrRevoked) {
		t.Fatalf("old KWDB data binding survived replacement: %v", err)
	}
	newQuery, err := contract.Require[contract.QueryProvider](replacement)
	if err != nil {
		t.Fatal(err)
	}
	newLease, err := newQuery.ReserveQuery(2)
	if err != nil {
		t.Fatal(err)
	}
	defer newLease.Release()
	if _, err := newLease.Execute(ctx, "public", "SELECT count(*) FROM records"); err != nil {
		t.Fatal("explicit KWDB recovery did not restore SQL", err)
	}
	if err := m.Disconnect(p.ID); err != nil {
		t.Fatal(err)
	}
	if m.IsConnected(p.ID) {
		t.Fatal("KWDB disconnect retained a published session")
	}
}
