package db2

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
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
)

// This test only targets a disposable NYADBIT instance on the local loopback.
func TestDB2ManagedDriverMetadataQueryAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_DB2_IT") != "1" {
		t.Skip("requires an isolated Db2 LUW fixture and verified agent package")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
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
	cfg := connections.DB2ManagedConfig{Host: "127.0.0.1", Database: "NYADBIT", Username: "db2inst1", DriverVersion: manifest.Version, DriverSHA256: digest, ConnectTimeoutSeconds: 100, QueryTimeoutSeconds: 15}
	if mode := os.Getenv("NYADB_DB2_TLS"); mode != "" {
		dir := os.Getenv("NYADB_DB2_TLS_DIR")
		cfg.Port, cfg.TLSMode, cfg.CertificateFile = 50001, mode, filepath.Join(dir, "server.pem")
		if mode == "verify-ca" {
			cfg.Host = "localhost"
		}
		reject := func(bad connections.DB2ManagedConfig, reason string) {
			t.Helper()
			s, e := p.OpenManaged(ctx, 1, bad, password)
			if e == nil {
				s.Close()
				t.Fatal("unexpected TLS success", reason)
			}
			var remote *agentbridge.RemoteError
			if !errors.As(e, &remote) || strings.Contains(e.Error(), password) {
				t.Fatal("expected safe JCC rejection", reason)
			}
			t.Log("rejected", reason)
		}
		for _, name := range []string{"missing.pem", "other.pem", ""} {
			bad := cfg
			bad.CertificateFile = ""
			if name != "" {
				bad.CertificateFile = filepath.Join(dir, name)
			}
			reject(bad, "untrusted server "+name)
		}
		if mode == "verify-full" {
			bad := cfg
			bad.Host = "localhost"
			reject(bad, "wrong server name")
		}
	}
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
	run(q, "CREATE PROCEDURE GET_COUNT(OUT N INTEGER) SPECIFIC COUNT_ALL LANGUAGE SQL READS SQL DATA SELECT COUNT(*) INTO N FROM "+schema+".ITEMS")
	created = append(created, "SPECIFIC PROCEDURE "+schema+".COUNT_ALL")
	run(q, "CREATE PROCEDURE GET_COUNT(IN K INTEGER, OUT N INTEGER) SPECIFIC COUNT_ONE LANGUAGE SQL READS SQL DATA SELECT COUNT(*) INTO N FROM "+schema+".ITEMS WHERE ID=K")
	created = append(created, "SPECIFIC PROCEDURE "+schema+".COUNT_ONE")
	run(q, "CREATE FUNCTION PLUS_ONE(A INTEGER) RETURNS INTEGER SPECIFIC PLUS_INT LANGUAGE SQL RETURN A+1")
	created = append(created, "SPECIFIC FUNCTION "+schema+".PLUS_INT")
	run(q, "CREATE FUNCTION PLUS_ONE(A VARCHAR(40)) RETURNS VARCHAR(41) SPECIFIC PLUS_TXT LANGUAGE SQL RETURN A || '一'")
	created = append(created, "SPECIFIC FUNCTION "+schema+".PLUS_TXT")
	r := run(q, "INSERT INTO ITEMS VALUES(1,'semi;colon',12.34); SELECT ID,LABEL,PRICE FROM ITEMS")
	if len(r.Steps) != 2 || len(r.Sets) == 0 {
		t.Fatal("lost statement results")
	}
	rows := r.Sets[len(r.Sets)-1].Rows
	if len(rows) != 1 || len(rows[0]) != 3 || rows[0][0].Kind != contract.Integer || rows[0][1].Text != "semi;colon" || rows[0][2].Kind != contract.Decimal || rows[0][2].Text != "12.34" {
		t.Fatalf("bad scalar projection: %+v", rows)
	}
	switch os.Getenv("NYADB_DB2_EXPLAIN_IT") {
	case "1":
		run(q, "CREATE SEQUENCE PLAN_CHECK START WITH 42 NO CACHE")
		created = append(created, "SEQUENCE "+schema+".PLAN_CHECK")
		verifyDB2Plan(t, ctx, s, schema, q)
		if scalar(q, "VALUES NEXT VALUE FOR PLAN_CHECK") != "42" {
			t.Fatal("EXPLAIN executed the source query")
		}
		run(q, "DROP SEQUENCE "+schema+".PLAN_CHECK")
		created = created[:len(created)-1]
	case "missing":
		id := scalar(q, "VALUES MON_GET_APPLICATION_HANDLE()")
		_, e := s.ExplainIsolated(ctx, schema, "SELECT * FROM ITEMS")
		var diagnostic *agentbridge.RemoteError
		if !errors.As(e, &diagnostic) || diagnostic.SQLState != "42704" || diagnostic.VendorCode == nil || *diagnostic.VendorCode != -219 || !strings.Contains(e.Error(), "EXPLAIN tables") {
			t.Fatal("missing EXPLAIN tables diagnostic", e)
		}
		if scalar(q, "VALUES MON_GET_APPLICATION_HANDLE()") != id || scalar(q, "VALUES CURRENT SCHEMA") != schema {
			t.Fatal("lost query session after plan failure")
		}
	}
	verifyDB2Import(t, ctx, s, schema, q)
	files, ok := q.(contract.QueryFileLease)
	if !ok {
		t.Fatal("SQL file support missing")
	}
	fileResult, err := files.ExecuteFile(ctx, "", strings.NewReader("\ufeffVALUES CURRENT SCHEMA; SELECT LABEL FROM ITEMS WHERE ID=1;"))
	if err != nil || len(fileResult.Sets) != 2 || len(fileResult.Sets[0].Rows) != 1 || len(fileResult.Sets[1].Rows) != 1 || strings.TrimSpace(fileResult.Sets[0].Rows[0][0].Text) != schema || fileResult.Sets[1].Rows[0][0].Text != "semi;colon" {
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
	programs := map[contract.ObjectRef]string{
		n.Object("procedure", `"GET_COUNT" SPECIFIC "COUNT_ALL"`): "SPECIFIC COUNT_ALL",
		n.Object("procedure", `"GET_COUNT" SPECIFIC "COUNT_ONE"`): "WHERE ID=K",
		n.Object("function", `"PLUS_ONE" SPECIFIC "PLUS_INT"`):    "RETURN A+1",
		n.Object("function", `"PLUS_ONE" SPECIFIC "PLUS_TXT"`):    "RETURN A || '一'",
	}
	items, err := s.Browse(ctx, n)
	if err != nil || len(items) != 2+len(programs) {
		t.Fatal("browse", items, err)
	}
	for _, item := range items {
		if item.Ref.Namespace() != n {
			t.Fatal("lost namespace")
		}
		if fragment, ok := programs[item.Ref]; ok {
			if !strings.Contains(item.Definition, fragment) {
				t.Fatal("wrong routine definition", item.Name)
			}
			if _, err := s.TableMetadata(ctx, item.Ref); !errors.Is(err, contract.ErrUnsupported) {
				t.Fatal("routine accepted as a table")
			}
			delete(programs, item.Ref)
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
	if len(programs) != 0 {
		t.Fatal("missing Db2 routines")
	}
	if _, err = s.Browse(ctx, contract.NamespaceRef{ProfileID: 99, Catalog: n.Catalog, Schema: n.Schema}); !errors.Is(err, connections.ErrInvalid) {
		t.Fatal("foreign profile", err)
	}
	run(q, "CREATE TABLE LONG_TEXT (ID INTEGER NOT NULL PRIMARY KEY, LABEL VARCHAR(5000))")
	created = append(created, "TABLE "+schema+".LONG_TEXT")
	prefix := strings.Repeat("文", 1025)
	run(q, "INSERT INTO LONG_TEXT VALUES (1,'"+prefix+"b'),(2,'"+prefix+"a')")
	run(q, "CREATE TABLE PAIRS (A SMALLINT NOT NULL, B BIGINT NOT NULL, LABEL VARCHAR(80), PRIMARY KEY(B,A))")
	created = append(created, "TABLE "+schema+".PAIRS")
	run(q, "CREATE TABLE AUTO_IDS (ID INTEGER GENERATED ALWAYS AS IDENTITY NOT NULL PRIMARY KEY, LABEL VARCHAR(80))")
	created = append(created, "TABLE "+schema+".AUTO_IDS")
	verifySequences(t, ctx, s, q, n)
	verifyForeignKeys(t, ctx, s, q, n)
	verifyTriggers(t, ctx, s, q, n)
	verifyIndexes(t, ctx, s, q, n)
	testDB2Grid(t, ctx, s, q, n)
	verifyBlockedCancellation(t, ctx, s, other, n)
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err = q.Execute(canceled, "", "DELETE FROM ITEMS"); !errors.Is(err, context.Canceled) {
		t.Fatal("pre-dispatch cancellation", err)
	}
	run(q, "UPDATE ITEMS SET LABEL='saved' WHERE ID=1")
	fromFile, fileErr := files.ExecuteFile(ctx, "", strings.NewReader("SELECT * FROM ABSENT_TABLE; DELETE FROM ITEMS"))
	if fileErr == nil || len(fromFile.Steps) != 2 || fromFile.Steps[1].State != "not_started" {
		t.Fatal("file dispatched suffix after failure", fileErr)
	}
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

func testDB2Grid(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	runtime := contract.ComposeData(s)
	if runtime.Saver == nil || runtime.Count == nil || runtime.AdvancedLoader == nil {
		t.Fatal("grid contract")
	}
	if _, err := q.Execute(ctx, "", "INSERT INTO ITEMS VALUES (2,'O''Reilly',NULL),(3,NULL,19.50)"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := q.Execute(ctx, "", "DELETE FROM ITEMS WHERE ID IN (2,3)"); err != nil {
			t.Error(err)
		}
	}()
	count, err := runtime.Count(ctx, n.ProfileID, n.Schema, "ITEMS")
	if err != nil || count != 3 {
		t.Fatal("count", count, err)
	}
	o := n.Object("table", "ITEMS")
	read := func(opt contract.DataOptions) *contract.DataPage {
		t.Helper()
		page, err := runtime.AdvancedLoader(ctx, n.ProfileID, n.Schema, opt.Object.Name, opt)
		if err != nil {
			t.Fatal("grid load", err)
		}
		if page.Object != opt.Object || !page.LiveRead || page.Editable == nil || *page.Editable != (opt.Object == o) {
			t.Fatal("wrong grid target")
		}
		return page
	}
	page := read(contract.DataOptions{Object: o, Limit: 1})
	if !page.HasMore || !page.StableOrder || len(page.Rows) != 1 || page.Rows[0][0].Value.Text != "1" || page.Rows[0][2].Value.Kind != contract.Decimal || page.Rows[0][2].Value.Text != "12.34" {
		t.Fatal("first page", page.Rows)
	}
	page = read(contract.DataOptions{Object: o, Limit: 2, Offset: 1})
	if page.HasMore || len(page.Rows) != 2 || page.Rows[0][2].Value.Kind != contract.Null || page.Rows[1][1].Value.Kind != contract.Null {
		t.Fatal("offset/null", page.Rows)
	}
	page = read(contract.DataOptions{Object: o, Limit: 3, FilterColumn: "LABEL", FilterMode: "equal", FilterValue: "O'Reilly"})
	if len(page.Rows) != 1 || page.Rows[0][0].Value.Text != "2" || strings.Contains(page.QuerySQL, "Reilly") {
		t.Fatal("quoted filter")
	}
	page = read(contract.DataOptions{Object: n.Object("view", "V_ITEMS"), Limit: 3, FilterColumn: "ID", FilterMode: "greater", FilterValue: "1", SortColumn: "ID", SortDescending: true})
	if len(page.Rows) != 2 || page.Rows[0][0].Value.Text != "3" {
		t.Fatal("view order", page.Rows)
	}
	page = read(contract.DataOptions{Object: n.Object("table", "LONG_TEXT"), Limit: 1, SortColumn: "LABEL"})
	if len(page.Rows) != 1 || page.Rows[0][0].Value.Text != "2" || !page.Rows[0][1].Truncated || !page.Rows[0][1].Value.Truncated || page.Rows[0][1].Value.Text != strings.Repeat("文", 1024) {
		t.Fatal("truncated preview or full value ordering")
	}
	testDB2Edits(t, ctx, s, q, n)
	foreignProfile, foreignCatalog := o, o
	foreignProfile.ProfileID++
	foreignCatalog.Catalog = "OTHER"
	for _, invalid := range []contract.DataOptions{
		{Object: foreignProfile, Limit: 1},
		{Object: foreignCatalog, Limit: 1},
		{Object: n.Object("view", "ITEMS"), Limit: 1},
		{Object: o, Limit: 1, SortColumn: "ID DESC"},
		{Object: o, Limit: 1, FilterMode: "equal", FilterColumn: "ID", FilterValue: "1 OR 1=1"},
		{Object: o, Limit: 1, UseKeyset: true},
		{Object: o, Limit: contract.DataMaxPageSize + 1},
	} {
		if _, err := runtime.AdvancedLoader(ctx, n.ProfileID, n.Schema, "ITEMS", invalid); err == nil {
			t.Fatal("invalid request accepted")
		}
	}
}

func testDB2Edits(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	runtime := contract.ComposeData(s)
	load := func() *contract.DataPage {
		t.Helper()
		p, err := runtime.AdvancedLoader(ctx, n.ProfileID, n.Schema, "ITEMS", contract.DataOptions{Limit: 10, Object: n.Object("table", "ITEMS")})
		if err != nil || len(p.Rows) < 3 || p.RowSnapshots[0] == nil || contract.DataColumnEditAllowed(p, "ID", "update") || !contract.DataColumnEditAllowed(p, "LABEL", "update") {
			t.Fatal("missing editable snapshot", err)
		}
		return p
	}
	check := func(edits ...contract.DataEdit) {
		t.Helper()
		result, err := runtime.Saver(ctx, n.ProfileID, n.Schema, "ITEMS", edits)
		if err != nil || result == nil || !result.CommitConfirmed || result.CommitUncertain || result.Applied != len(edits) || len(result.Outcomes) != len(edits) || !result.RefreshRequired || result.NativeJSON == "" {
			t.Fatal("save", err, result)
		}
	}
	first := load()
	update := contract.DataEdit{Kind: "update", Original: first.RowSnapshots[1], Values: map[string]contract.DataValue{"LABEL": {Kind: contract.Text, Text: "中'O;--"}, "PRICE": {Kind: contract.Decimal, Text: "-9.90"}}}
	insert := contract.DataEdit{Kind: "insert", Values: map[string]contract.DataValue{"ID": {Kind: contract.Integer, Text: "4"}}}
	check(update, insert)
	page := load()
	if len(page.Rows) != 4 || page.Rows[1][1].Value.Text != "中'O;--" || page.Rows[1][2].Value.Text != "-9.90" || page.Rows[3][1].Value.Text != "initial" {
		t.Fatal("committed batch values")
	}
	if _, err := q.Execute(ctx, "", "UPDATE ITEMS SET LABEL=LABEL || ' ' WHERE ID=2"); err != nil {
		t.Fatal(err)
	}
	update.Original = page.RowSnapshots[1]
	update.Values = map[string]contract.DataValue{"LABEL": {Kind: contract.Null, Null: true}}
	remove := contract.DataEdit{Kind: "delete", Original: page.RowSnapshots[3]}
	result, err := runtime.Saver(ctx, n.ProfileID, n.Schema, "ITEMS", []contract.DataEdit{remove, update})
	if !errors.Is(err, contract.ErrDataConflict) || result.Applied != 0 || result.CommitConfirmed || result.CommitUncertain || len(result.Outcomes) != 0 {
		t.Fatal("conflict rollback", result, err)
	}
	page = load()
	if len(page.Rows) != 4 || page.Rows[1][1].Value.Text != "中'O;-- " {
		t.Fatal("partial write after conflict")
	}
	for _, bad := range []contract.DataEdit{
		{Kind: "update", Original: page.RowSnapshots[0], Values: map[string]contract.DataValue{"ID": {Text: "123"}}},
		{Kind: "update", Original: page.RowSnapshots[0], Values: map[string]contract.DataValue{"PRICE": {Text: "1.111"}}},
		{Kind: "insert", Values: map[string]contract.DataValue{"ID": {Text: "4);DELETE FROM ITEMS;--"}}},
	} {
		if _, err := runtime.Saver(ctx, n.ProfileID, n.Schema, "ITEMS", []contract.DataEdit{bad}); err == nil {
			t.Fatal("invalid edit accepted")
		}
	}
	// A constraint error on the second statement must undo the first.
	result, err = runtime.Saver(ctx, n.ProfileID, n.Schema, "ITEMS", []contract.DataEdit{remove, {Kind: "insert", Values: map[string]contract.DataValue{"ID": {Text: "1"}}}})
	var remote *agentbridge.RemoteError
	if !errors.As(err, &remote) || result.CommitConfirmed || result.CommitUncertain || result.Applied != 0 || len(load().Rows) != 4 {
		t.Fatal("constraint failure rollback", err, result)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := runtime.Saver(canceled, n.ProfileID, n.Schema, "ITEMS", []contract.DataEdit{remove}); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled save", err)
	}
	wrong := *page.RowSnapshots[3]
	wrong.Ref.Object.Catalog = "OTHER"
	if _, err := runtime.Saver(ctx, n.ProfileID, n.Schema, "ITEMS", []contract.DataEdit{{Kind: "delete", Original: &wrong}}); !errors.Is(err, connections.ErrInvalid) {
		t.Fatal("foreign edit", err)
	}
	update.Original = page.RowSnapshots[1]
	check(update, remove)
	page = load()
	if len(page.Rows) != 3 || !page.Rows[1][1].Null {
		t.Fatal("delete or NULL lost")
	}

	for _, name := range []string{"AUTO_IDS", "V_ITEMS", "LONG_TEXT"} {
		if _, err := runtime.Saver(ctx, n.ProfileID, n.Schema, name, []contract.DataEdit{insert}); !errors.Is(err, contract.ErrDataReadOnly) {
			t.Fatal("expected read-only", name, err)
		}
	}
	savePair := func(e contract.DataEdit) *contract.DataPage {
		t.Helper()
		result, err := runtime.Saver(ctx, n.ProfileID, n.Schema, "PAIRS", []contract.DataEdit{e})
		if err != nil || !result.CommitConfirmed {
			t.Fatal("composite save", err, result)
		}
		p, err := runtime.AdvancedLoader(ctx, n.ProfileID, n.Schema, "PAIRS", contract.DataOptions{Object: n.Object("table", "PAIRS"), Limit: 10})
		if err != nil {
			t.Fatal("read composite", err)
		}
		return p
	}
	pair := savePair(contract.DataEdit{Kind: "insert", Values: map[string]contract.DataValue{"A": {Text: "-32768"}, "B": {Text: "9223372036854775807"}, "LABEL": {Text: ""}}})
	if len(pair.Rows) != 1 || pair.RowRefs[0] == nil || len(pair.RowRefs[0].Columns) != 2 || pair.Rows[0][0].Value.Text != "-32768" || pair.Rows[0][1].Value.Text != "9223372036854775807" || pair.Rows[0][2].Value.Kind != contract.Text || pair.Rows[0][2].Value.Text != "" {
		t.Fatal("composite key or empty text lost")
	}
	pair = savePair(contract.DataEdit{Kind: "delete", Original: pair.RowSnapshots[0]})
	if len(pair.Rows) != 0 {
		t.Fatal("composite delete")
	}
}
