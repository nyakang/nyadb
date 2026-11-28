package firebird

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

func TestFirebirdNativeOptimisticEditsDefaultsRollbackAndIncarnation(t *testing.T) {
	f, store, c := fixture(t)
	ctx := context.Background()
	s, e := (Provider{Store: store, Started: f.started, Observe: func(method string, r agentbridge.Receipt) {
		if r.RemoteError != nil {
			t.Logf("%s: %s", method, r.OriginalResponse())
		}
	}}).OpenManaged(ctx, 10201, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	q, e := s.ReserveQuery(10201)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Release()
	sql := func(source string) contract.SQLResult {
		t.Helper()
		r, e := q.Execute(ctx, c.Database, source)
		if e != nil {
			t.Fatal(source, e)
		}
		return r
	}
	sql(`CREATE TABLE "Edits102" ("id" BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,"label" VARCHAR(40) CHARACTER SET UTF8 DEFAULT '猫' COLLATE UNICODE_CI_AI,"amount" DECIMAL(38,8) DEFAULT 1.25 NOT NULL CHECK("amount">=0),"computed" COMPUTED BY("amount"*2),"raw" VARBINARY(8),"note" BLOB SUB_TYPE TEXT CHARACTER SET UTF8)`)
	sql(`CREATE TABLE "Audit102" ("id" BIGINT,"label" VARCHAR(40) CHARACTER SET UTF8)`)
	sql(`CREATE TRIGGER "AuditTrigger102" FOR "Edits102" ACTIVE AFTER INSERT OR UPDATE OR DELETE AS BEGIN INSERT INTO "Audit102" VALUES(COALESCE(NEW."id",OLD."id"),NEW."label");END`)
	reads, edits := s.DataReads(), s.DataEdits()
	save := func(changes []contract.DataEdit) *contract.DataEditResult {
		t.Helper()
		r, e := edits.Saver(ctx, s.profileID, c.Database, "Edits102", changes)
		if e != nil || !r.CommitConfirmed || r.CommitUncertain || r.Applied != len(changes) || len(r.Outcomes) != len(changes) || !json.Valid([]byte(r.NativeJSON)) {
			t.Fatal("confirmed native save", r, e)
		}
		return r
	}
	inserted := save([]contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"raw": {Kind: contract.Binary, Binary: true, Bytes: []byte{0, 255, 128}}}}})
	page, e := reads.Loader(ctx, s.profileID, c.Database, "Edits102", 0, 10)
	if e != nil || len(page.Rows) != 1 || !*page.Editable || page.Rows[0][0].Value.Text != "1" || page.Rows[0][1].Value.Text != "猫" || page.Rows[0][2].Value.Text != "1.25000000" || page.Rows[0][3].Value.Text != "2.50000000" {
		t.Fatal("default identity/computed", page, e)
	}
	updated := save([]contract.DataEdit{{Kind: "update", Original: page.RowSnapshots[0], Values: map[string]contract.DataValue{"label": {Text: "aA"}, "amount": {Text: "123456789012345678901234567890.12345678"}}}})
	row, e := reads.RowReader(ctx, s.profileID, c.Database, "Edits102", *page.RowRefs[0])
	if e != nil {
		t.Fatal(e)
	}
	save([]contract.DataEdit{{Kind: "update", Original: row.Snapshot, Values: map[string]contract.DataValue{"amount": {Default: true}, "note": {Kind: contract.Text, Text: "x' ; -- 猫😀"}, "raw": {Kind: contract.Binary, Bytes: []byte{128, 255, 0}}}}})
	fresh, e := reads.Loader(ctx, s.profileID, c.Database, "Edits102", 0, 10)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(fresh.Rows[0][4].Value.Bytes, []byte{128, 255, 0}) || fresh.Rows[0][5].Value.Text != "x' ; -- 猫😀" {
		t.Fatal("native typed bytes/literal", fresh.Rows)
	}
	audit := sql(`SELECT COUNT(*) FROM "Audit102"`).Sets[0].Rows[0][0].Text
	rolled, e := edits.Saver(ctx, s.profileID, c.Database, "Edits102", []contract.DataEdit{{Kind: "update", Original: fresh.RowSnapshots[0], Values: map[string]contract.DataValue{"amount": {Text: "2"}}}, {Kind: "insert", Values: map[string]contract.DataValue{"amount": {Text: "-1"}}}})
	if e == nil || rolled.CommitConfirmed || rolled.CommitUncertain || rolled.Applied != 0 || len(rolled.Outcomes) != 0 {
		t.Fatal("failed batch not rolled back", rolled, e)
	}
	if sql(`SELECT COUNT(*) FROM "Audit102"`).Sets[0].Rows[0][0].Text != audit || sql(`SELECT "amount" FROM "Edits102" WHERE "id"=1`).Sets[0].Rows[0][0].Text != "1.25000000" {
		t.Fatal("rollback left row or trigger writes")
	}
	sql(`UPDATE "Edits102" SET "label"='Aa' WHERE "id"=1`)
	conflict, e := edits.Saver(ctx, s.profileID, c.Database, "Edits102", []contract.DataEdit{{Kind: "update", Original: fresh.RowSnapshots[0], Values: map[string]contract.DataValue{"amount": {Text: "3"}}}})
	if !errors.Is(e, contract.ErrDataConflict) || conflict.CommitUncertain || conflict.Applied != 0 {
		t.Fatal("collation original conflict", conflict, e)
	}
	fresh, e = reads.Loader(ctx, s.profileID, c.Database, "Edits102", 0, 10)
	if e != nil {
		t.Fatal(e)
	}
	for _, field := range []string{"id", "computed"} {
		r, e := edits.Saver(ctx, s.profileID, c.Database, "Edits102", []contract.DataEdit{{Kind: "update", Original: fresh.RowSnapshots[0], Values: map[string]contract.DataValue{field: {Text: "4"}}}})
		if !errors.Is(e, contract.ErrUnsupported) || r.CommitConfirmed || r.CommitUncertain {
			t.Fatal("generated field assigned", field, r, e)
		}
	}
	sql(`COMMENT ON TABLE "Edits102" IS 'changed after read'`)
	stale, e := edits.Saver(ctx, s.profileID, c.Database, "Edits102", []contract.DataEdit{{Kind: "delete", Original: fresh.RowSnapshots[0]}})
	if !errors.Is(e, contract.ErrDataConflict) || stale.CommitUncertain {
		t.Fatal("changed original metadata admitted", stale, e)
	}
	fresh, e = reads.Loader(ctx, s.profileID, c.Database, "Edits102", 0, 10)
	if e != nil {
		t.Fatal(e)
	}
	deleted := save([]contract.DataEdit{{Kind: "delete", Original: fresh.RowSnapshots[0]}})
	if count, e := reads.Count(ctx, s.profileID, c.Database, "Edits102"); e != nil || count != 0 {
		t.Fatal("native delete", count, e)
	}
	sql(`CREATE TABLE "Recreated102" ("id" INTEGER PRIMARY KEY,"label" VARCHAR(10))`)
	sql(`INSERT INTO "Recreated102" VALUES(1,'same')`)
	before, e := reads.Loader(ctx, s.profileID, c.Database, "Recreated102", 0, 10)
	if e != nil {
		t.Fatal(e)
	}
	sql(`DROP TABLE "Recreated102"`)
	sql(`CREATE TABLE "Recreated102" ("id" INTEGER PRIMARY KEY,"label" VARCHAR(10))`)
	sql(`INSERT INTO "Recreated102" VALUES(1,'same')`)
	recreated, e := edits.Saver(ctx, s.profileID, c.Database, "Recreated102", []contract.DataEdit{{Kind: "delete", Original: before.RowSnapshots[0]}})
	if !errors.Is(e, contract.ErrDataConflict) || recreated.CommitUncertain {
		t.Fatal("recreated identical table admitted", recreated, e)
	}
	f.evidence(t, "edits102.json", map[string]any{"insert": inserted, "update": updated, "rollback": rolled, "conflict": conflict, "delete": deleted, "stale_metadata": stale, "recreated_table": recreated, "independent_trigger_rollback": true})
}

func TestFirebirdNativeEditBoundariesAndOriginalSnapshotValidation(t *testing.T) {
	f, store, c := fixture(t)
	ctx := context.Background()
	s, e := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 10202, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	q, e := s.ReserveQuery(10202)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Release()
	for _, sql := range []string{
		`CREATE TABLE "Bounds102" ("id" INTEGER PRIMARY KEY,"raw" BLOB SUB_TYPE BINARY,"text" BLOB SUB_TYPE TEXT CHARACTER SET UTF8,"amount" DECIMAL(38,8),"flag" BOOLEAN,"stamp" TIMESTAMP WITH TIME ZONE)`,
		`CREATE TABLE "LimitEdit102" ("id" INTEGER PRIMARY KEY,"raw" BLOB SUB_TYPE BINARY)`,
	} {
		if _, e = q.Execute(ctx, c.Database, sql); e != nil {
			t.Fatal(e)
		}
	}
	saves := s.DataEdits().Saver
	text := "\x00猫😀'--" + strings.Repeat("猫😀", 1800)
	values := map[string]contract.DataValue{"id": {Text: "1"}, "raw": {Kind: contract.Binary, Bytes: []byte{0, 255, 128}}, "text": {Text: text}, "amount": {Text: "123456789012345678901234567890.12345678"}, "flag": {Text: "true"}, "stamp": {Text: "2026-11-29 12:34:56.7891 Asia/Shanghai"}}
	inserted, e := saves(ctx, s.profileID, c.Database, "Bounds102", []contract.DataEdit{{Kind: "insert", Values: values}})
	if e != nil || !inserted.CommitConfirmed {
		t.Fatal("typed save", e)
	}
	page, e := s.DataReads().Loader(ctx, s.profileID, c.Database, "Bounds102", 0, 10)
	if e != nil {
		t.Fatal(e)
	}
	full, e := s.DataReads().RowReader(ctx, s.profileID, c.Database, "Bounds102", *page.RowRefs[0])
	if e != nil || full.Values["text"].Text != text || full.Values["stamp"].Text != "2026-11-29 12:34:56.7891 Asia/Shanghai" {
		t.Fatal("complete values", e)
	}
	copied := contract.CloneDataMutationSnapshot(contract.DataMutationSnapshot{Edits: []contract.DataEdit{{Kind: "update", Original: full.Snapshot, Values: map[string]contract.DataValue{"amount": {Text: "2"}}}}}).Edits
	copied[0].Original.Original[2].Text = "forged"
	rejected, e := saves(ctx, s.profileID, c.Database, "Bounds102", copied)
	if e == nil || rejected.CommitConfirmed || rejected.CommitUncertain {
		t.Fatal("forged original admitted", e)
	}
	changed, e := saves(ctx, s.profileID, c.Database, "Bounds102", []contract.DataEdit{{Kind: "update", Original: full.Snapshot, Values: map[string]contract.DataValue{"flag": {Text: "false"}}}})
	if e != nil || !changed.CommitConfirmed {
		t.Fatal("values snapshot boolean/timezone", e)
	}
	for _, bad := range []string{"1234567890123456789012345678901.12345678", "0.000000001", "1e1001"} {
		r, e := saves(ctx, s.profileID, c.Database, "Bounds102", []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"id": {Text: "2"}, "amount": {Text: bad}}}})
		var native transactionReceipt
		if e == nil || r.CommitConfirmed || r.CommitUncertain || json.Unmarshal([]byte(r.NativeJSON), &native) != nil || len(native.Statements) != 0 {
			t.Fatal("lossy decimal dispatched", bad, e)
		}
	}
	payload := bytes.Repeat([]byte{255}, contract.DataEditMaxBytes-1)
	exact, e := saves(ctx, s.profileID, c.Database, "LimitEdit102", []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"id": {Text: "1"}, "raw": {Kind: contract.Binary, Bytes: payload}}}})
	if e != nil || !exact.CommitConfirmed {
		t.Fatal("exact 1MiB combined write", e)
	}
	limited, e := saves(ctx, s.profileID, c.Database, "LimitEdit102", []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"id": {Text: "2"}, "raw": {Kind: contract.Binary, Bytes: append(payload, 255)}}}})
	if !errors.Is(e, contract.ErrDataEditLimit) || limited.CommitConfirmed || limited.CommitUncertain {
		t.Fatal("over-limit write", e)
	}
	for _, id := range []string{"2", "3"} {
		v := map[string]contract.DataValue{"id": {Text: id}, "raw": {Kind: contract.Binary, Bytes: []byte{}}, "text": {Text: ""}}
		if id == "3" {
			v["raw"] = contract.DataValue{Null: true}
			v["text"] = contract.DataValue{Null: true}
		}
		r, e := saves(ctx, s.profileID, c.Database, "Bounds102", []contract.DataEdit{{Kind: "insert", Values: v}})
		if e != nil || !r.CommitConfirmed {
			t.Fatal("empty/null save", e)
		}
	}
	f.evidence(t, "edit-boundaries102.json", map[string]any{"typed": inserted, "values_snapshot": changed, "forged_original": rejected, "combined_1MiB": exact, "over_limit": limited, "empty_null_stored": true})
}

func TestFirebirdNativeWriteSnapshotConflictAndCancellation(t *testing.T) {
	f, store, c := fixture(t)
	ctx := context.Background()
	admin, e := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 10203, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close()
	q, e := admin.ReserveQuery(10203)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Release()
	sql := func(source string) contract.SQLResult {
		t.Helper()
		r, e := q.Execute(ctx, c.Database, source)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	sql(`CREATE TABLE "Concurrent102" ("id" INTEGER PRIMARY KEY,"value" INTEGER)`)
	sql(`INSERT INTO "Concurrent102" VALUES(1,1)`)
	var conflictArmed atomic.Bool
	var observerErr error
	s, e := (Provider{Store: store, Started: f.started, Observe: func(method string, r agentbridge.Receipt) {
		if method == "structure-catalog" && conflictArmed.CompareAndSwap(true, false) {
			_, observerErr = q.Execute(ctx, c.Database, `UPDATE "Concurrent102" SET "value"=2 WHERE "id"=1`)
		}
	}}).OpenManaged(ctx, 10204, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	page, e := s.DataReads().Loader(ctx, s.profileID, c.Database, "Concurrent102", 0, 10)
	if e != nil {
		t.Fatal(e)
	}
	conflictArmed.Store(true)
	r, e := s.DataEdits().Saver(ctx, s.profileID, c.Database, "Concurrent102", []contract.DataEdit{{Kind: "update", Original: page.RowSnapshots[0], Values: map[string]contract.DataValue{"value": {Text: "3"}}}})
	if observerErr != nil || !errors.Is(e, contract.ErrDataConflict) || r.CommitUncertain || r.Applied != 0 {
		t.Fatal("native snapshot conflict", e, observerErr)
	}
	var native transactionReceipt
	if json.Unmarshal([]byte(r.NativeJSON), &native) != nil || len(native.Statements) != 1 || native.Statements[0].Receipt.RemoteError == nil || native.Statements[0].Receipt.RemoteError.SQLState != "40001" {
		t.Fatal("original conflict SQLSTATE missing")
	}
	sql(`CREATE TABLE "CancelEdit102" ("id" INTEGER PRIMARY KEY,"value" INTEGER)`)
	sql(`INSERT INTO "CancelEdit102" VALUES(1,1)`)
	sql(`CREATE TABLE "CancelAudit102" ("id" INTEGER)`)
	sql(`CREATE TRIGGER "SlowWrite102" FOR "CancelEdit102" ACTIVE AFTER UPDATE AS DECLARE VARIABLE I BIGINT;BEGIN INSERT INTO "CancelAudit102" VALUES(NEW."id");I=0;WHILE(I<1000000000) DO I=I+1;END`)
	page, e = s.DataReads().Loader(ctx, s.profileID, c.Database, "CancelEdit102", 0, 10)
	if e != nil {
		t.Fatal(e)
	}
	request, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	type result struct {
		saved *contract.DataEditResult
		err   error
	}
	done := make(chan result, 1)
	go func() {
		r, e := s.DataEdits().Saver(request, s.profileID, c.Database, "CancelEdit102", []contract.DataEdit{{Kind: "update", Original: page.RowSnapshots[0], Values: map[string]contract.DataValue{"value": {Text: "4"}}}})
		done <- result{r, e}
	}()
	observed := false
	until := time.Now().Add(15 * time.Second)
	for time.Now().Before(until) {
		r := sql(`SELECT COUNT(*) FROM MON$STATEMENTS WHERE MON$STATE=1 AND MON$ATTACHMENT_ID<>CURRENT_CONNECTION AND MON$SQL_TEXT STARTING WITH 'UPDATE "CancelEdit102"'`)
		if r.Sets[0].Rows[0][0].Text != "0" {
			observed = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !observed {
		t.Fatal("native update not observed")
	}
	cancel()
	var canceled result
	select {
	case canceled = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("native cancellation did not settle")
	}
	if !errors.Is(canceled.err, context.Canceled) || canceled.saved.CommitConfirmed || canceled.saved.CommitUncertain || canceled.saved.Applied != 0 {
		t.Fatal("cancellation not rolled back", canceled.err)
	}
	if json.Unmarshal([]byte(canceled.saved.NativeJSON), &native) != nil || len(native.Statements) != 1 || !native.Statements[0].Receipt.ExecutorAcknowledged || !native.Statements[0].Receipt.CancellationRequested || native.Rollback == nil || !controlAcknowledged(native.Rollback.Receipt) {
		t.Fatal("original executor rollback receipt missing")
	}
	if sql(`SELECT "value" FROM "CancelEdit102" WHERE "id"=1`).Sets[0].Rows[0][0].Text != "1" || sql(`SELECT COUNT(*) FROM "CancelAudit102"`).Sets[0].Rows[0][0].Text != "0" {
		t.Fatal("canceled row/trigger changed")
	}
	f.evidence(t, "edit-cancel102.json", map[string]any{"native_conflict": r, "cancel": canceled.saved, "server_executor_observed": observed, "row_and_trigger_rollback": true})
}

func TestFirebirdNativeDatabaseFileReplacementRejectsOriginalWrites(t *testing.T) {
	f, store, c := fixture(t)
	ctx := context.Background()
	if f.IdentityDatabase != "/var/lib/firebird/data/identity102.fdb" || f.Container == "" || f.Owner == "" {
		t.Fatal("missing owned replacement fixture")
	}
	owner := func() {
		t.Helper()
		raw, e := exec.Command("docker", "inspect", f.Container).Output()
		if e != nil {
			t.Fatal(e)
		}
		var records []struct {
			Id     string
			Config struct{ Labels map[string]string }
		}
		if json.Unmarshal(raw, &records) != nil || len(records) != 1 || records[0].Id != f.Container || records[0].Config.Labels["nyadb.firebird.fixture"] != f.Owner {
			t.Fatal("original fixture ownership changed")
		}
	}
	owner()
	c.Database = f.IdentityDatabase
	s, e := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 10220, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	page, e := s.DataReads().Loader(ctx, s.profileID, c.Database, "NativeTypes99", 0, 1)
	if e != nil {
		t.Fatal(e)
	}
	before, e := s.DataReads().TableMetadata(ctx, s.profileID, c.Database, "NativeTypes99")
	if e != nil {
		t.Fatal(e)
	}
	originalIdentity := s.process.databaseIdentity
	// Shut down only this owned database before making the byte-for-byte copy.
	// Idle pooled attachments otherwise keep the server file open. Authentication
	// is inherited through the child environment, never placed in arguments/logs.
	owner()
	shutdown := exec.Command("docker", "exec", "-e", "ISC_USER=SYSDBA", "-e", "ISC_PASSWORD", f.Container, "/opt/firebird/bin/gfix", "-shut", "full", "-force", "0", f.IdentityDatabase)
	shutdown.Env = append(os.Environ(), "ISC_PASSWORD="+os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if output, e := shutdown.CombinedOutput(); e != nil {
		t.Fatal("shutdown owned database", string(output), e)
	}
	owner()
	command := exec.Command("docker", "exec", f.Container, "sh", "-c", `cp -p /var/lib/firebird/data/identity102.fdb /var/lib/firebird/data/replacement102.fdb && mv /var/lib/firebird/data/identity102.fdb /var/lib/firebird/data/original102.fdb && mv /var/lib/firebird/data/replacement102.fdb /var/lib/firebird/data/identity102.fdb`)
	if output, e := command.CombinedOutput(); e != nil {
		t.Fatal("replace owned database", string(output), e)
	}
	online := exec.Command("docker", "exec", "-e", "ISC_USER=SYSDBA", "-e", "ISC_PASSWORD", f.Container, "/opt/firebird/bin/gfix", "-online", "normal", f.IdentityDatabase)
	online.Env = shutdown.Env
	if output, e := online.CombinedOutput(); e != nil {
		t.Fatal("online owned replacement", string(output), e)
	}
	rejected, e := s.DataEdits().Saver(ctx, s.profileID, c.Database, "NativeTypes99", []contract.DataEdit{{Kind: "delete", Original: page.RowSnapshots[0]}})
	if !errors.Is(e, contract.ErrSQLSessionLost) || rejected.CommitConfirmed || rejected.CommitUncertain || rejected.Applied != 0 || s.Alive() {
		t.Fatal("replacement accepted original write", e)
	}
	var receipt transactionReceipt
	if json.Unmarshal([]byte(rejected.NativeJSON), &receipt) != nil || len(receipt.Statements) != 0 {
		t.Fatal("replacement dispatched an original write")
	}
	if _, e = s.DataReads().Loader(ctx, s.profileID, c.Database, "NativeTypes99", 0, 1); e == nil {
		t.Fatal("original process rebound to replacement")
	}
	replacement, e := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 10220, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer replacement.Close()
	after, e := replacement.DataReads().TableMetadata(ctx, 10220, c.Database, "NativeTypes99")
	if e != nil || before.Incarnation != after.Incarnation || originalIdentity == replacement.process.databaseIdentity {
		t.Fatal("replacement identity evidence", e)
	}
	if count, e := replacement.DataReads().Count(ctx, 10220, c.Database, "NativeTypes99"); e != nil || count != 3 {
		t.Fatal("old delete affected replacement", count, e)
	}
	f.evidence(t, "database-replacement102.json", map[string]any{"same_relation_incarnation": before.Incarnation, "original_database_identity": originalIdentity, "replacement_database_identity": replacement.process.databaseIdentity, "old_write": rejected, "original_runtime_revoked": true, "explicit_new_session": true})
}
