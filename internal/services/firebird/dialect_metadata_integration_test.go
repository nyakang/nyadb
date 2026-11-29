package firebird

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
)

func TestFirebirdNativeDialectOneMetadataAndOriginalWorkload(t *testing.T) {
	f, store, config := fixture(t)
	ctx := context.Background()
	provider := Provider{Store: store, Started: f.started}
	admin, err := provider.OpenManaged(ctx, 11701, config, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	seed, err := admin.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer seed.Release()
	password := "Aa7!" + rand.Text()
	execute := func(sql string) {
		t.Helper()
		if _, err := seed.Execute(ctx, config.Database, sql); err != nil {
			t.Fatal("seed", err)
		}
	}
	for _, sql := range []string{
		`CREATE USER DIALECT117 PASSWORD ` + sqltext.Literal(password),
		`CREATE ROLE READ117`,
		`CREATE TABLE " Dialect.Table117"("id" BIGINT PRIMARY KEY,"text" VARCHAR(30) CHARACTER SET UTF8, "wide" NUMERIC(38,8) DEFAULT 1.125)`,
		`INSERT INTO " Dialect.Table117" VALUES(9223372036854775807,'original 猫',123456789012345678901234567890.12345678)`,
		`CREATE TABLE DIALECT_TX117(ID INTEGER PRIMARY KEY,TXT VARCHAR(30) CHARACTER SET UTF8)`,
		`INSERT INTO DIALECT_TX117 VALUES(1,'original')`,
		`CREATE SEQUENCE " Dialect.Seq117" START WITH 9223372036854775805 INCREMENT BY -7`,
		`GRANT SELECT ON " Dialect.Table117" TO ROLE READ117`,
		`GRANT SELECT,UPDATE ON DIALECT_TX117 TO ROLE READ117`,
		`GRANT READ117 TO USER DIALECT117`,
	} {
		execute(sql)
	}
	c := config
	c.SQLDialect = 1
	c.Username = "DIALECT117"
	c.Role = "read117"
	s, err := provider.OpenManaged(ctx, 11702, c, password)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	capabilities := s.Capabilities()
	if !capabilities.Query || !capabilities.Metadata || capabilities.EditableTables || capabilities.Export || capabilities.FieldChunks {
		t.Fatal("unverified dialect grid advertised")
	}
	q, err := s.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	query := func(sql string) contract.SQLResult {
		t.Helper()
		result, e := q.Execute(ctx, c.Database, sql)
		if e != nil {
			t.Fatal("dialect1 query", e)
		}
		return result
	}
	identity := query(`SELECT CURRENT_CONNECTION,CURRENT_USER,CURRENT_ROLE,"literal" FROM RDB$DATABASE`)
	row := identity.Sets[0].Rows[0]
	if row[1].Text != "DIALECT117" || row[2].Text != "READ117" || row[3].Text != "literal" {
		t.Fatal("original query dialect/role changed", row)
	}
	attachment := row[0].Text
	names, err := s.Namespaces(ctx)
	if err != nil || len(names) != 1 {
		t.Fatal("dialect1 namespaces", err)
	}
	objects, err := s.Browse(ctx, s.Namespace(""))
	if err != nil {
		t.Fatal("dialect1 browse", err)
	}
	foundTable, foundSequence := false, false
	for _, object := range objects {
		if object.Ref == s.Namespace("").Object("table", " Dialect.Table117") {
			foundTable = true
		}
		if object.Ref == s.Namespace("").Object("sequence", " Dialect.Seq117") {
			foundSequence = true
			if object.Sequence == nil || object.Sequence.Start != 9223372036854775805 || object.Sequence.Increment != -7 {
				t.Fatal("metadata inherited dialect1 numeric rounding")
			}
		}
	}
	if !foundTable || !foundSequence {
		t.Fatal("exact native objects missing")
	}
	object := s.Namespace("").Object("table", " Dialect.Table117")
	structure, err := s.TableMetadata(ctx, object)
	if err != nil {
		t.Fatal(err)
	}
	if len(structure.Columns) != 3 || structure.Columns[0].DataType != "BIGINT" || structure.Columns[2].Type != "NUMERIC(38,8)" {
		t.Fatal("metadata native types changed")
	}
	var ddl string
	for _, d := range structure.Definitions {
		if d.Kind == "TABLE DDL" {
			ddl = d.SQL
		}
	}
	if !strings.Contains(ddl, `CREATE TABLE " Dialect.Table117"`) || !strings.Contains(ddl, "NUMERIC(38,8)") {
		t.Fatal("native declaration missing")
	}
	if query(`SELECT CURRENT_CONNECTION,"literal" FROM RDB$DATABASE`).Sets[0].Rows[0][0].Text != attachment {
		t.Fatal("metadata replaced original workload")
	}
	transaction := openNative(t, s.process, false)
	txAttachment := nativeScalar(t, transaction, "SELECT CURRENT_CONNECTION FROM RDB$DATABASE")
	nativeCall(t, transaction, "begin_manual_transaction", nil)
	nativeSQL(t, transaction, "UPDATE DIALECT_TX117 SET TXT='uncommitted' WHERE ID=1")
	if _, err := s.TableMetadata(ctx, object); err != nil {
		t.Fatal(err)
	}
	native := nativeSQL(t, transaction, "SELECT TXT FROM DIALECT_TX117")
	if native.Sets[0].Rows[0][0].Text != "uncommitted" {
		t.Fatal("metadata changed workload transaction")
	}
	other, err := seed.Execute(ctx, config.Database, "SELECT TXT FROM DIALECT_TX117")
	if err != nil || other.Sets[0].Rows[0][0].Text != "original" {
		t.Fatal("uncommitted write escaped", err)
	}
	nativeCall(t, transaction, "rollback_manual_transaction", nil)
	if nativeScalar(t, transaction, "SELECT TXT FROM DIALECT_TX117") != "original" || nativeScalar(t, transaction, "SELECT CURRENT_CONNECTION FROM RDB$DATABASE") != txAttachment {
		t.Fatal("original rollback lost")
	}
	_, _ = transaction.Close()
	q.Release()
	// One metadata reserve and three original dialect1 workloads retain a single
	// shared physical budget even though their JDBC dialect properties differ.
	var workloads []*ManagedSession
	for i := 0; i < 3; i++ {
		workloads = append(workloads, openNative(t, s.process, false))
	}
	metadata := openNative(t, s.process, true)
	if got := nativeScalar(t, metadata, "SELECT COUNT(*) FROM MON$ATTACHMENTS WHERE MON$USER=CURRENT_USER"); got != "4" {
		t.Fatal("split dialect exceeded physical budget", got)
	}
	for _, workload := range workloads {
		if nativeScalar(t, workload, `SELECT "literal" FROM RDB$DATABASE`) != "literal" {
			t.Fatal("workload dialect changed")
		}
	}
	if nativeScalar(t, metadata, `SELECT 7 AS "quoted alias" FROM RDB$DATABASE`) != "7" {
		t.Fatal("metadata did not retain dialect3")
	}
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	extra, receipts, err := s.process.OpenSession(short, false)
	cancel()
	if extra != nil || err == nil || len(receipts) != 0 {
		t.Fatal("full workload pool dispatched extra attachment", err)
	}
	for _, workload := range workloads {
		_, _ = workload.Close()
	}
	before, err := s.structure(ctx, metadata, object)
	if err != nil {
		t.Fatal(err)
	}
	execute(`ALTER TABLE " Dialect.Table117" ADD "later" INTEGER`)
	after, err := s.structure(ctx, metadata, object)
	if err != nil || len(before.Columns) != 3 || len(after.Columns) != 3 {
		t.Fatal("original metadata snapshot changed", err)
	}
	_, _ = metadata.Close()
	fresh, err := s.TableMetadata(ctx, object)
	if err != nil || len(fresh.Columns) != 4 {
		t.Fatal("fresh metadata did not see native DDL", err)
	}
	for cycle := 0; cycle < 4; cycle++ {
		original := openNative(t, s.process, false)
		read := openNative(t, s.process, true)
		if nativeScalar(t, original, `SELECT "literal" FROM RDB$DATABASE`) != "literal" {
			t.Fatal("pooled query dialect changed")
		}
		if nativeScalar(t, read, `SELECT 7 AS "quoted alias" FROM RDB$DATABASE`) != "7" {
			t.Fatal("pooled metadata dialect changed")
		}
		_, _ = read.Close()
		_, _ = original.Close()
	}
	// The native workload can decline a quoted mixed-case role in dialect1.
	// Its metadata must not gain the distinct role that dialect3 would accept.
	execute(`CREATE ROLE "Mixed117"`)
	execute(`GRANT "Mixed117" TO USER DIALECT117`)
	for _, configured := range []string{`"Mixed117"`, "MISSING117"} {
		mismatchConfig := c
		mismatchConfig.Role = configured
		process := startNativeWithPassword117(t, f, store, mismatchConfig, password)
		workload := openNative(t, process, false)
		meta := openNative(t, process, true)
		if nativeScalar(t, workload, "SELECT CURRENT_ROLE FROM RDB$DATABASE") != "NONE" || nativeScalar(t, meta, "SELECT CURRENT_ROLE FROM RDB$DATABASE") != "NONE" {
			t.Fatal("metadata acquired different role from original dialect1 workload")
		}
		_, _ = workload.Close()
		_, _ = meta.Close()
		if err := process.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if s.process.params != nil || s.process.metadataParams != nil {
		t.Fatal("closed captured credentials retained")
	}
	if _, err = s.TableMetadata(ctx, object); !errors.Is(err, contract.ErrRevoked) {
		t.Fatal("closed dialect provider admitted metadata", err)
	}
	f.evidence(t, "dialect117.json", map[string]any{"original_query_dialect_and_role": true, "metadata_exact_types_and_sequence": true, "separate_attachment_same_global_budget": true, "metadata_preserves_workload_transaction": true, "snapshot_across_native_ddl": true, "four_close_reopen_cycles": true, "closed_params_released": true, "metadata_cannot_gain_different_role": true, "original_structure": structure, "fresh_structure": fresh, "ddl": ddl, "unverified_grid_capabilities_disabled": true})
}

func startNativeWithPassword117(t *testing.T, f nativeFixture, store *driverstore.Store, c connections.FirebirdManagedConfig, password string) *ManagedProcess {
	t.Helper()
	p, err := StartManaged(context.Background(), store, c, password, f.started)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}
