package firebird

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
)

type nativeFixture struct {
	Container, Owner, IdentityDatabase                  string
	Archive, SHA256, Version, Directory, Host, Database string
	Port                                                int
}

func fixture(t *testing.T) (nativeFixture, *driverstore.Store, connections.FirebirdManagedConfig) {
	t.Helper()
	if os.Getenv("NYADB_FIREBIRD_IT") != "1" {
		t.Skip("requires owned real Firebird fixture")
	}
	var f nativeFixture
	raw, err := os.ReadFile(os.Getenv("NYADB_FIREBIRD_FIXTURE"))
	if err != nil || json.Unmarshal(raw, &f) != nil {
		t.Fatal("fixture unavailable")
	}
	store, err := driverstore.New(filepath.Join(t.TempDir(), "drivers"))
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(f.Archive)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err = store.Install(context.Background(), file, f.SHA256); err != nil {
		t.Fatal(err)
	}
	c := connections.FirebirdManagedConfig{Host: f.Host, Port: f.Port, Database: f.Database, Username: "SYSDBA", DriverVersion: f.Version, DriverSHA256: f.SHA256, ConnectTimeoutSeconds: 20, MaxConnections: 4, MetadataReserve: 1, PoolWaitMillis: 3000}
	// Race instrumentation also covers the complete pinned JRE/package hashes
	// before the original process starts. Keep that fixture setup allowance
	// separate from cancellation, pool wait and database execution deadlines.
	if os.Getenv("NYADB_FIREBIRD_RACE") == "1" {
		c.ConnectTimeoutSeconds = 120
	}
	return f, store, c
}
func (f nativeFixture) started(pid int) error {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return err
	}
	fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	if len(fields) < 20 {
		return errors.New("missing process identity")
	}
	raw, _ := json.Marshal(map[string]any{"pid": pid, "start_ticks": fields[19]})
	file, err := os.OpenFile(filepath.Join(f.Directory, "processes.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.Write(append(raw, '\n'))
	return err
}
func (f nativeFixture) evidence(t *testing.T, name string, v any) {
	t.Helper()
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.Directory, name), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
func nativeCall(t *testing.T, s *ManagedSession, method string, params any) agentbridge.Receipt {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	r, err := s.Call(ctx, method, params)
	if err != nil {
		t.Fatal(method, err)
	}
	if !r.ExecutorAcknowledged || len(r.OriginalResponse()) == 0 {
		t.Fatal("original response absent")
	}
	return r
}
func nativeSQL(t *testing.T, s *ManagedSession, sql string) contract.SQLResult {
	t.Helper()
	r := nativeCall(t, s, "execute_query", map[string]any{"sql": sql, "maxRows": 100})
	q, err := agentbridge.DecodeQuery(r, DecodeValue)
	if err != nil {
		t.Fatal(err)
	}
	return q.SQL
}
func nativeScalar(t *testing.T, s *ManagedSession, sql string) string {
	t.Helper()
	q := nativeSQL(t, s, sql)
	if len(q.Sets) != 1 || len(q.Sets[0].Rows) != 1 || len(q.Sets[0].Rows[0]) != 1 {
		t.Fatal("scalar shape")
	}
	return q.Sets[0].Rows[0][0].Text
}
func startNative(t *testing.T, f nativeFixture, store *driverstore.Store, c connections.FirebirdManagedConfig) *ManagedProcess {
	t.Helper()
	p, err := StartManaged(context.Background(), store, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"), f.started)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}
func openNative(t *testing.T, p *ManagedProcess, metadata bool) *ManagedSession {
	t.Helper()
	s, receipts, err := p.OpenSession(context.Background(), metadata)
	if err != nil {
		for _, r := range receipts {
			t.Logf("original open failure: %s", r.OriginalResponse())
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.Close() })
	return s
}

func TestFirebirdNativeManagedProviderExactValuesMetadataAndProcedures(t *testing.T) {
	f, store, c := fixture(t)
	// Use the actual archive to check corruption and wrong-pin rejection before
	// the same provider opens a real database with the valid package below.
	raw, err := os.ReadFile(f.Archive)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)/2] ^= 1
	if _, err = store.Install(context.Background(), bytes.NewReader(raw), f.SHA256); !errors.Is(err, driverstore.ErrPackage) {
		t.Fatal("corrupt archive admitted", err)
	}
	wrong := c
	wrong.DriverSHA256 = strings.Repeat("0", 64)
	launched := false
	if _, err = StartManaged(context.Background(), store, wrong, os.Getenv("NYADB_FIREBIRD_PASSWORD"), func(int) error { launched = true; return nil }); !errors.Is(err, ErrManagedDriver) || launched {
		t.Fatal("wrong package pin launched", err)
	}
	var mu sync.Mutex
	var receipts []map[string]any
	p := Provider{Store: store, Started: f.started, Observe: func(method string, r agentbridge.Receipt) {
		mu.Lock()
		defer mu.Unlock()
		receipts = append(receipts, map[string]any{"method": method, "receipt": r, "original": json.RawMessage(r.OriginalResponse())})
	}}
	s, err := p.OpenManaged(context.Background(), 9901, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q, err := s.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	expectedVersion := os.Getenv("NYADB_FIREBIRD_EXPECT_VERSION")
	if expectedVersion != "5.0.0" && expectedVersion != "5.0.3" {
		t.Fatal("fixture native version missing")
	}
	version, err := q.Execute(context.Background(), c.Database, "SELECT RDB$GET_CONTEXT('SYSTEM','ENGINE_VERSION') FROM RDB$DATABASE")
	if err != nil || version.Truncated || len(version.Sets) != 1 || len(version.Sets[0].Rows) != 1 || len(version.Sets[0].Rows[0]) != 1 || version.Sets[0].Rows[0][0].Kind != contract.Text || version.Sets[0].Rows[0][0].Text != expectedVersion {
		t.Fatal("provider is not bound to requested native release", err)
	}
	result, err := q.Execute(context.Background(), c.Database, `SELECT * FROM "NativeTypes99" ORDER BY "id"`)
	if err != nil {
		t.Fatal(err)
	}
	rows := result.Sets[0].Rows
	if len(rows) != 3 || rows[0][3].Kind != contract.Binary || rows[0][3].Bytes == nil || len(rows[0][3].Bytes) != 0 || rows[1][3].Kind != contract.Null || rows[2][0].Text != "9223372036854775807" || rows[2][1].Text != "123456789012345678901234567890.12345678" || !rows[2][3].Truncated {
		t.Fatal("public exact types/truncation changed")
	}
	if rows[2][3].Bytes[255] != 255 || rows[2][4].Kind != contract.Text || !rows[2][4].Truncated {
		t.Fatal("binary/text BLOB projection")
	}
	for _, sql := range []string{
		`CREATE TABLE "A_B99" ("Exact" INTEGER PRIMARY KEY)`, `CREATE TABLE "AxB99" ("Wrong" INTEGER)`,
		`CREATE TABLE "A%B99" ("Exact" INTEGER PRIMARY KEY)`, `CREATE TABLE "A\B99" ("Exact" INTEGER PRIMARY KEY)`,
		`CREATE TABLE " Leading99" ("Exact" INTEGER PRIMARY KEY)`,
		`SET TERM ^ ;
CREATE PROCEDURE "Proc99" RETURNS (N INTEGER) AS DECLARE VARIABLE S VARCHAR(10); BEGIN S=q'[x;^]'; BEGIN N=CASE WHEN S=q'[x;^]' THEN 7 ELSE 0 END; END SUSPEND; END^
SET TERM ; ^
SELECT * FROM "Proc99";`,
		`CREATE PACKAGE "Pack99" AS BEGIN FUNCTION "F" RETURNS INTEGER; END;
CREATE PACKAGE BODY "Pack99" AS BEGIN FUNCTION "F" RETURNS INTEGER AS BEGIN RETURN 9; END END;`,
		`CREATE SEQUENCE "Seq99" START WITH 3 INCREMENT BY 2`,
		`CREATE VIEW "View99" AS SELECT "id" FROM "NativeTypes99"`,
	} {
		if _, err = q.Execute(context.Background(), c.Database, sql); err != nil {
			t.Fatal(err)
		}
	}
	for sql, want := range map[string]string{`SELECT N FROM "Proc99"`: "7", `SELECT "Pack99"."F"() FROM RDB$DATABASE`: "9"} {
		result, e := q.Execute(context.Background(), c.Database, sql)
		if e != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][0].Text != want {
			t.Fatal("native procedure/package result", result, e)
		}
	}
	names, err := s.Namespaces(context.Background())
	if err != nil || len(names) != 1 || names[0].Ref.Schema != "" {
		t.Fatal(names, err)
	}
	objects, err := s.Browse(context.Background(), s.Namespace(""))
	if err != nil {
		t.Fatal(err)
	}
	wanted := map[string]bool{"NativeTypes99": false, `"Proc99"`: false, "Seq99": false, "View99": false}
	for _, o := range objects {
		if _, ok := wanted[o.Name]; ok {
			wanted[o.Name] = true
		}
	}
	for n, found := range wanted {
		if !found {
			t.Fatal("missing object", n)
		}
	}
	var structures []*contract.TableStructure
	for _, name := range []string{"A_B99", "A%B99", `A\B99`, " Leading99"} {
		structure, e := s.TableMetadata(context.Background(), s.Namespace("").Object("table", name))
		if e != nil || len(structure.Columns) != 1 || structure.Columns[0].Name != "Exact" || structure.Columns[0].Key != "PRI" {
			t.Fatal("metadata pattern escaped original identity", name, structure, e)
		}
		structures = append(structures, structure)
	}
	if _, err = s.TableMetadata(context.Background(), s.Namespace("").Object("table", "a_b99")); !errors.Is(err, connections.ErrNotFound) {
		t.Fatal("case alias admitted", err)
	}
	if _, err = q.Execute(context.Background(), "foreign", `SELECT 1 FROM RDB$DATABASE`); !errors.Is(err, connections.ErrInvalid) {
		t.Fatal("foreign database admitted", err)
	}
	if _, err = q.Execute(context.Background(), c.Database, `SELECT VALUE_BLOB FROM UNKNOWN_BLOB99`); err == nil {
		t.Fatal("unknown BLOB subtype admitted")
	}
	if _, err = q.Execute(context.Background(), c.Database, `SELECT 1 FROM RDB$DATABASE`); err != nil {
		t.Fatal("rejected subtype poisoned known query", err)
	}
	if err = store.Remove(context.Background(), "firebird", c.DriverVersion); !errors.Is(err, driverstore.ErrBusy) {
		t.Fatal("active package not pinned", err)
	}
	q.Release()
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if err = store.Remove(context.Background(), "firebird", c.DriverVersion); err != nil {
		t.Fatal(err)
	}
	f.evidence(t, "provider.json", map[string]any{"native_version": expectedVersion, "objects": objects, "structures": structures, "receipts": receipts, "package_released": true, "corrupt_archive_rejected": true, "wrong_pin_rejected_before_launch": true})
}

func TestFirebirdNativeTransactionsAttachmentAffinityAndCancellation(t *testing.T) {
	f, store, c := fixture(t)
	p := startNative(t, f, store, c)
	a, b := openNative(t, p, false), openNative(t, p, false)
	parked := openNative(t, p, false)
	wait, stop := context.WithTimeout(context.Background(), 100*time.Millisecond)
	_, waitingReceipts, waitErr := p.OpenSession(wait, false)
	stop()
	if !errors.Is(waitErr, context.DeadlineExceeded) || len(waitingReceipts) != 0 {
		t.Fatal("pool saturation dispatched another attachment", waitErr)
	}
	metadata := openNative(t, p, true)
	if nativeScalar(t, metadata, "SELECT 1 FROM RDB$DATABASE") != "1" {
		t.Fatal("metadata reserve starved by workload")
	}
	_, _ = metadata.Close()
	// Repeated close/open catches asynchronous native eviction races.
	for cycle := range 12 {
		t.Logf("original attachment eviction cycle %d", cycle)
		parkedID := nativeScalar(t, parked, "SELECT CURRENT_CONNECTION FROM RDB$DATABASE")
		nativeSQL(t, parked, "SELECT RDB$SET_CONTEXT('USER_SESSION','closed99','private') FROM RDB$DATABASE")
		nativeCall(t, parked, "begin_manual_transaction", nil)
		nativeSQL(t, parked, "INSERT INTO TX99 VALUES (99,'must rollback on close')")
		if _, err := parked.Close(); err != nil {
			t.Fatal(err)
		}
		replacement := openNative(t, p, false)
		if nativeScalar(t, replacement, "SELECT CURRENT_CONNECTION FROM RDB$DATABASE") == parkedID || nativeScalar(t, b, "SELECT COUNT(*) FROM TX99 WHERE ID=99") != "0" {
			t.Fatal("closed attachment or uncommitted write reused")
		}
		if v := nativeSQL(t, replacement, "SELECT RDB$GET_CONTEXT('USER_SESSION','closed99') FROM RDB$DATABASE"); v.Sets[0].Rows[0][0].Kind != contract.Null {
			t.Fatal("closed session context leaked")
		}
		parked = replacement
	}
	_, _ = parked.Close()
	attachment := nativeScalar(t, a, "SELECT CURRENT_CONNECTION FROM RDB$DATABASE")
	if attachment == nativeScalar(t, b, "SELECT CURRENT_CONNECTION FROM RDB$DATABASE") {
		t.Fatal("physical attachment shared")
	}
	nativeSQL(t, a, "SELECT RDB$SET_CONTEXT('USER_SESSION','nyadb99','retained') FROM RDB$DATABASE")
	nativeCall(t, a, "begin_manual_transaction", nil)
	nativeSQL(t, a, "UPDATE TX99 SET VALUE_TEXT='rolled back' WHERE ID=1")
	if nativeScalar(t, b, "SELECT VALUE_TEXT FROM TX99 WHERE ID=1") != "original" {
		t.Fatal("uncommitted update escaped attachment")
	}
	nativeCall(t, a, "rollback_manual_transaction", nil)
	if nativeScalar(t, a, "SELECT CURRENT_CONNECTION FROM RDB$DATABASE") != attachment || nativeScalar(t, a, "SELECT RDB$GET_CONTEXT('USER_SESSION','nyadb99') FROM RDB$DATABASE") != "retained" {
		t.Fatal("rollback lost original attachment")
	}
	r, err := a.Call(context.Background(), "execute_transaction", map[string]any{"statements": []string{"UPDATE TX99 SET VALUE_TEXT='must rollback' WHERE ID=1", "INSERT INTO TX99 VALUES (1,'duplicate')"}})
	if err == nil || !r.ExecutorAcknowledged || r.RemoteError == nil {
		t.Fatal("failed transaction acknowledgement", err)
	}
	if nativeScalar(t, b, "SELECT VALUE_TEXT FROM TX99 WHERE ID=1") != "original" {
		t.Fatal("failed transaction partially committed")
	}
	nativeCall(t, a, "begin_manual_transaction", nil)
	nativeSQL(t, a, "UPDATE TX99 SET VALUE_TEXT='committed' WHERE ID=1")
	nativeCall(t, a, "commit_manual_transaction", nil)
	if nativeScalar(t, a, "SELECT CURRENT_CONNECTION FROM RDB$DATABASE") != attachment || nativeScalar(t, b, "SELECT VALUE_TEXT FROM TX99 WHERE ID=1") != "committed" {
		t.Fatal("commit identity/readback")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct {
		r agentbridge.Receipt
		e error
	}, 1)
	go func() {
		r, e := a.Call(ctx, "execute_query", map[string]any{"sql": "EXECUTE BLOCK AS DECLARE VARIABLE I BIGINT; BEGIN I=0; WHILE (1=1) DO I=I+1; END", "maxRows": 1})
		done <- struct {
			r agentbridge.Receipt
			e error
		}{r, e}
	}()
	// Confirm execution in the real server before canceling its original request.
	deadline := time.Now().Add(10 * time.Second)
	observed := false
	for time.Now().Before(deadline) {
		n := nativeScalar(t, b, "SELECT COUNT(*) FROM MON$STATEMENTS WHERE MON$ATTACHMENT_ID="+attachment+" AND MON$STATE=1")
		if n == "1" {
			observed = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !observed {
		t.Fatal("real executor did not start")
	}
	cancel()
	select {
	case v := <-done:
		if !errors.Is(v.e, context.Canceled) || !v.r.CancellationRequested || !v.r.ExecutorAcknowledged {
			t.Fatal("cancellation lacked executor acknowledgement", v.e, v.r)
		}
		f.evidence(t, "cancel.json", v.r)
	case <-time.After(20 * time.Second):
		t.Fatal("executor cancellation did not settle")
	}
	if nativeScalar(t, b, "SELECT VALUE_TEXT FROM TX99 WHERE ID=1") != "committed" {
		t.Fatal("cancel affected another attachment")
	}
	f.evidence(t, "transactions.json", map[string]any{"original_attachment": attachment, "failed_transaction": r, "rollback_retained_state": true, "commit_retained_state": true, "executor_observed": observed, "metadata_reserve": true, "closed_attachment_evicted": true, "close_rolled_back": true, "eviction_cycles": 12})
}

func TestFirebirdNativeLegacyEncodingAndCompleteBinaryReadback(t *testing.T) {
	f, store, c := fixture(t)
	var evidence []map[string]any
	for _, charset := range []string{"GBK", "GB18030", "BIG5"} {
		config := c
		config.Charset = "ISO8859_1"
		config.DataCharset = charset
		p := startNative(t, f, store, config)
		s := openNative(t, p, false)
		if nativeScalar(t, s, "SELECT VALUE_TEXT FROM LEGACY99_"+charset+" WHERE ID=1") != "中文" {
			t.Fatal("legacy read", charset)
		}
		nativeSQL(t, s, "UPDATE LEGACY99_"+charset+" SET VALUE_TEXT='中文修改' WHERE ID=1")
		if nativeScalar(t, s, "SELECT VALUE_TEXT FROM LEGACY99_"+charset+" WHERE ID=1") != "中文修改" {
			t.Fatal("legacy write", charset)
		}
		_, _ = s.Close()
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		evidence = append(evidence, map[string]any{"charset": charset, "read_write": true})
	}
	p := startNative(t, f, store, c)
	s := openNative(t, p, false)
	result := nativeSQL(t, s, `SELECT "binary","note" FROM "NativeTypes99" WHERE "id"=9223372036854775807`)
	row := result.Sets[0].Rows[0]
	want := make([]byte, 1<<20)
	for i := range want {
		want[i] = byte(i)
	}
	if !bytes.Equal(row[0].Bytes, want) || row[1].Text != strings.Repeat("备注 猫", 16384) {
		t.Fatal("complete BLOB lost bytes")
	}
	f.evidence(t, "values.json", map[string]any{"binary_bytes": len(row[0].Bytes), "text_bytes": len(row[1].Text), "legacy": evidence})
}

func TestFirebirdNativeOriginalProcessLossExplicitRecoveryAndBadAuth(t *testing.T) {
	f, store, c := fixture(t)
	p := startNative(t, f, store, c)
	s := openNative(t, p, false)
	old := nativeScalar(t, s, "SELECT CURRENT_CONNECTION FROM RDB$DATABASE")
	process, err := os.FindProcess(p.PID())
	if err != nil {
		t.Fatal(err)
	}
	if err = process.Kill(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for p.Alive() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	r, err := s.Call(context.Background(), "execute_query", map[string]any{"sql": "INSERT INTO TX99 VALUES (42,'must not replay')", "maxRows": 1})
	if err == nil || r.Dispatched {
		t.Fatal("dead original replayed write", err, r)
	}
	_ = p.Close()
	fresh := startNative(t, f, store, c)
	other := openNative(t, fresh, false)
	if next := nativeScalar(t, other, "SELECT CURRENT_CONNECTION FROM RDB$DATABASE"); next == old {
		t.Fatal("explicit recovery reused original")
	}
	if nativeScalar(t, other, "SELECT COUNT(*) FROM TX99 WHERE ID=42") != "0" {
		t.Fatal("recovery replayed SQL")
	}
	bad, err := StartManaged(context.Background(), store, c, "intentionally-wrong-password-99", f.started)
	if err != nil {
		t.Fatal(err)
	}
	_, receipts, err := bad.OpenSession(context.Background(), false)
	if err == nil {
		t.Fatal("wrong authentication accepted")
	}
	_ = bad.Close()
	if strings.Contains(err.Error(), "intentionally-wrong-password-99") {
		t.Fatal("password in ordinary error")
	}
	f.evidence(t, "recovery.json", map[string]any{"original_attachment": old, "no_replay": true, "failed_auth": receipts, "loss": r, "pid": strconv.Itoa(p.PID())})
}
