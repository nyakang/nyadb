package iris

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
)

// This test only targets a disposable USER instance on the local loopback.
func TestIRISManagedDriverMetadataQueryAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_IRIS_IT") != "1" {
		t.Skip("requires an isolated IRIS Community fixture and verified agent package")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	secret, err := os.ReadFile(os.Getenv("NYADB_IRIS_PASSWORD_FILE"))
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
	packageFile, err := os.Open(os.Getenv("NYADB_IRIS_PACKAGE"))
	if err != nil {
		t.Fatal(err)
	}
	defer packageFile.Close()
	digest := os.Getenv("NYADB_IRIS_SHA256")
	manifest, err := store.Install(ctx, packageFile, digest)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := store.RemovePinned(context.Background(), "iris", manifest.Version, digest); e != nil {
			t.Error("package still in use after close", e)
		}
	}()
	p := Provider{Store: store}
	port, err := strconv.Atoi(os.Getenv("NYADB_IRIS_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("missing fixture loopback port")
	}
	cfg := connections.IRISManagedConfig{Port: port, Host: "127.0.0.1", Database: "USER", Username: "_SYSTEM", DriverVersion: manifest.Version, DriverSHA256: digest, ConnectTimeoutSeconds: 100, QueryTimeoutSeconds: 60}
	var remote *agentbridge.RemoteError
	if wrong, e := p.OpenManaged(ctx, 1, cfg, password+"-invalid"); e == nil {
		wrong.Close()
		t.Fatal("accepted incorrect password")
	} else if strings.Contains(e.Error(), password) {
		t.Fatal("unsanitized authentication failure")
	} else if !errors.As(e, &remote) {
		t.Fatal("expected original IRIS rejection", e)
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
	if err := store.RemovePinned(ctx, "iris", cfg.DriverVersion, digest); !errors.Is(err, driverstore.ErrBusy) {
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
	// Cleanup gets a new handle even if the original session was revoked.
	var created []string
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Minute)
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
	}()
	job := scalar(q, "SELECT $JOB AS PID")
	if job == "" || scalar(other, "SELECT $JOB AS PID") == job || scalar(q, "SELECT $JOB AS PID") != job {
		t.Fatal("lost document affinity")
	}
	table := schema + ".Records"
	run(q, "CREATE TABLE "+table+" (RecordKey INTEGER NOT NULL PRIMARY KEY, Label VARCHAR(80), Enabled BIT, Price DECIMAL(12,2))")
	created = append(created, "TABLE "+table)
	r := run(q, "INSERT INTO "+table+" (RecordKey,Label,Enabled,Price) VALUES (-7,'中文;''abc',1,12.34); SELECT RecordKey,Label,Enabled,Price FROM "+table)
	if len(r.Steps) != 2 || len(r.Sets) != 1 || len(r.Sets[0].Rows) != 1 {
		t.Fatal("lost statement results")
	}
	row := r.Sets[0].Rows[0]
	if len(row) != 4 || row[0].Kind != contract.Integer || row[0].Text != "-7" || row[1].Text != "中文;'abc" || row[2].Kind != contract.Integer || row[2].Text != "1" || row[3].Kind != contract.Decimal || row[3].Text != "12.34" {
		t.Fatal("bad typed row", row)
	}
	run(q, "CREATE VIEW "+schema+".Summary AS SELECT RecordKey,Label FROM "+table)
	created = append(created, "VIEW "+schema+".Summary")
	files, ok := q.(contract.QueryFileLease)
	if !ok {
		t.Fatal("SQL file support missing")
	}
	fileResult, err := files.ExecuteFile(ctx, "", strings.NewReader("\ufeffSELECT $JOB AS PID; SELECT Label FROM "+table+" WHERE RecordKey=-7;"))
	if err != nil || len(fileResult.Sets) != 2 || len(fileResult.Sets[0].Rows) != 1 || len(fileResult.Sets[1].Rows) != 1 || fileResult.Sets[0].Rows[0][0].Text != job || fileResult.Sets[1].Rows[0][0].Text != "中文;'abc" {
		t.Fatal("file lost the document session or typed results", err)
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
		if item.Ref == n.Object("procedure", "Records_Extent") {
			continue
		}
		meta, err := s.TableMetadata(ctx, item.Ref)
		if item.Ref == n.Object("view", "Summary") {
			if err != nil || meta.Object != item.Ref || len(meta.Columns) != 2 || !strings.Contains(meta.Definition, "Records") {
				t.Fatal("view", err, meta)
			}
			continue
		}
		if item.Ref != n.Object("table", "Records") {
			t.Fatal("unexpected object", item.Ref)
		}
		if err != nil || meta.Object != item.Ref || len(meta.Columns) < 4 || !strings.Contains(meta.Definition, "Records") || len(meta.Indexes) == 0 {
			t.Fatal("structure", err, meta)
		}
		primary := false
		for _, col := range meta.Columns {
			if col.Name == "RecordKey" && col.Key == "PRI" && !col.Nullable {
				primary = true
			}
		}
		if !primary {
			t.Fatal("missing key", meta.Columns)
		}
	}
	if _, err = s.Browse(ctx, contract.NamespaceRef{ProfileID: 99, Catalog: n.Catalog, Schema: n.Schema}); !errors.Is(err, connections.ErrInvalid) {
		t.Fatal("foreign profile", err)
	}
	run(q, "CREATE TABLE "+schema+".AutoItems (MyKey INTEGER IDENTITY PRIMARY KEY,Label VARCHAR(40))")
	created = append(created, "TABLE "+schema+".AutoItems")
	testIRISGrid(t, ctx, s, q, n)
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err = q.Execute(canceled, "", "DELETE FROM "+table); !errors.Is(err, context.Canceled) {
		t.Fatal("pre-dispatch cancellation", err)
	}
	run(q, "UPDATE "+table+" SET Label='saved',Enabled=NULL WHERE RecordKey=-7")
	fromFile, fileErr := files.ExecuteFile(ctx, "", strings.NewReader("SELECT * FROM "+schema+".Missing; DELETE FROM "+table))
	if fileErr == nil || len(fromFile.Steps) != 2 || fromFile.Steps[1].State != "not_started" {
		t.Fatal("file dispatched suffix after failure", fileErr)
	}
	failed, e := q.Execute(ctx, "", "SELECT * FROM "+schema+".Missing; DELETE FROM "+table)
	if e == nil || len(failed.Steps) != 2 || failed.Steps[1].State != "not_started" {
		t.Fatal("lost failure boundary", e, failed.Steps)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Execute(ctx, "", "DELETE FROM "+table); err == nil {
		t.Fatal("revoked lease executed")
	}
	recovered := open()
	defer recovered.Close()
	fresh := reserve(recovered, 3)
	defer fresh.Release()
	if scalar(fresh, "SELECT Label FROM "+table+" WHERE RecordKey=-7 AND Enabled IS NULL") != "saved" {
		t.Fatal("recovery lost committed data or replayed SQL")
	}
}

func testIRISGrid(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	r := contract.ComposeData(s)
	if r.AdvancedLoader == nil || r.Count == nil || r.Saver == nil {
		t.Fatal("grid capabilities")
	}
	for _, values := range []string{"(0,NULL,0,NULL)", "(2,'O''Reilly',NULL,0.01)"} {
		if _, err := q.Execute(ctx, n.Schema, "INSERT INTO "+n.Schema+".Records (RecordKey,Label,Enabled,Price) VALUES "+values); err != nil {
			t.Fatal("add grid rows", err)
		}
	}
	if count, err := r.Count(ctx, n.ProfileID, n.Schema, "Records"); err != nil || count != 3 {
		t.Fatal("count", count, err)
	}
	o := n.Object("table", "Records")
	load := func(opt contract.DataOptions) *contract.DataPage {
		t.Helper()
		p, err := r.AdvancedLoader(ctx, n.ProfileID, n.Schema, opt.Object.Name, opt)
		if err != nil || p.Object != opt.Object || p.Editable == nil || *p.Editable != (opt.Object == o) || !p.LiveRead {
			t.Fatal("load", err)
		}
		return p
	}
	first := load(contract.DataOptions{Object: o, Limit: 2})
	if !first.StableOrder || !first.HasMore || len(first.Rows) != 2 || first.Rows[0][0].Value.Text != "-7" || first.Rows[0][2].Value.Text != "1" || !first.Rows[1][1].Null || first.Rows[1][2].Value.Text != "0" {
		t.Fatal("first page", first.Rows)
	}
	next := load(contract.DataOptions{Object: o, Limit: 2, Offset: 2})
	if next.HasMore || len(next.Rows) != 1 || next.Rows[0][0].Value.Text != "2" || next.Rows[0][3].Value.Text != "0.01" || !next.Rows[0][2].Null {
		t.Fatal("offset", next.Rows)
	}
	sorted := load(contract.DataOptions{Object: o, Limit: 2, SortColumn: "RecordKey", SortDescending: true, FilterColumn: "RecordKey", FilterMode: "greater", FilterValue: "-1"})
	if len(sorted.Rows) != 2 || sorted.Rows[0][0].Value.Text != "2" || sorted.Rows[1][0].Value.Text != "0" {
		t.Fatal("sort", sorted.Rows)
	}
	view := load(contract.DataOptions{Object: n.Object("view", "Summary"), Limit: 2, FilterColumn: "Label", FilterMode: "equal", FilterValue: "O'Reilly"})
	if len(view.Rows) != 1 || view.Rows[0][0].Value.Text != "2" || strings.Contains(view.QuerySQL, "Reilly") {
		t.Fatal("view", view.Rows)
	}
	for _, opt := range []contract.DataOptions{
		{Object: n.Object("view", "Records"), Limit: 1},
		{Object: o, Limit: 1, FilterColumn: "RecordKey", FilterMode: "equal", FilterValue: "1 OR 1=1"},
		{Object: o, Limit: 1, SortColumn: "bogus"},
	} {
		if _, err := r.AdvancedLoader(ctx, n.ProfileID, n.Schema, o.Name, opt); err == nil {
			t.Fatal("invalid page accepted")
		}
	}

	auto := load(contract.DataOptions{Object: n.Object("table", "AutoItems"), Limit: 1})
	if len(auto.ColumnMetadata) != 2 || !auto.ColumnMetadata[0].Generated {
		t.Fatal("identity metadata missing", auto.ColumnMetadata)
	}
	if first.RowSnapshots[0] == nil || contract.DataColumnEditAllowed(first, "RecordKey", "update") {
		t.Fatal("missing original key")
	}
	save := func(edits ...contract.DataEdit) {
		t.Helper()
		result, err := r.Saver(ctx, n.ProfileID, n.Schema, "Records", edits)
		if err != nil || !result.CommitConfirmed || result.Applied != len(edits) || !result.RefreshRequired || result.NativeJSON == "" {
			t.Fatal("batch save", err, result)
		}
	}
	update := contract.DataEdit{Kind: "update", Original: first.RowSnapshots[0], Values: map[string]contract.DataValue{"Label": {Text: "中'文;abc"}, "Enabled": {Text: "0"}, "Price": {Text: "-22.43"}}}
	insert := contract.DataEdit{Kind: "insert", Values: map[string]contract.DataValue{"RecordKey": {Text: "8"}, "Label": {Text: "new"}, "Price": {Kind: contract.Null, Null: true}}}
	save(update, insert)
	all := contract.DataOptions{Object: o, Limit: 5}
	changed := load(all)
	if len(changed.Rows) != 4 || changed.Rows[0][1].Value.Text != "中'文;abc" || changed.Rows[0][2].Value.Text != "0" || changed.Rows[0][3].Value.Text != "-22.43" || !changed.Rows[3][3].Null {
		t.Fatal("saved values", changed.Rows)
	}
	remove := contract.DataEdit{Kind: "delete", Original: changed.RowSnapshots[3]}
	update.Original = changed.RowSnapshots[0]
	update.Values = map[string]contract.DataValue{"Label": {Kind: contract.Null, Null: true}}
	if _, err := q.Execute(ctx, n.Schema, "UPDATE "+n.Schema+".Records SET Label='中''文;ABC' WHERE RecordKey=-7"); err != nil {
		t.Fatal(err)
	}
	result, err := r.Saver(ctx, n.ProfileID, n.Schema, "Records", []contract.DataEdit{remove, update})
	if !errors.Is(err, contract.ErrDataConflict) || result.Applied != 0 || result.CommitConfirmed || result.CommitUncertain {
		t.Fatal("stale rollback", err, result)
	}
	restored := load(all)
	if len(restored.Rows) != 4 || restored.Rows[0][1].Value.Text != "中'文;ABC" {
		t.Fatal("rollback or external change lost", restored.Rows)
	}
	update.Original = restored.RowSnapshots[0]
	save(update, remove)
	final := load(all)
	if len(final.Rows) != 3 || !final.Rows[0][1].Null {
		t.Fatal("null/delete", final.Rows)
	}
	for _, bad := range []map[string]contract.DataValue{
		{"RecordKey": {Text: "1"}}, {"Enabled": {Text: "2"}}, {"Price": {Text: "3.456"}}, {"Label": {Text: strings.Repeat("字", 81)}},
	} {
		if _, err := r.Saver(ctx, n.ProfileID, n.Schema, "Records", []contract.DataEdit{{Kind: "update", Original: final.RowSnapshots[0], Values: bad}}); err == nil {
			t.Fatal("invalid edit accepted")
		}
	}
	if _, err := r.Saver(ctx, n.ProfileID, n.Schema, "AutoItems", []contract.DataEdit{insert}); !errors.Is(err, contract.ErrDataReadOnly) {
		t.Fatal("identity allowed", err)
	}
}
