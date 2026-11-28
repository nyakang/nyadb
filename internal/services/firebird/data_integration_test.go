package firebird

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestFirebirdNativeSharedDataReadsPagesAndInspector(t *testing.T) {
	f, store, c := fixture(t)
	s, e := (Provider{Store: store, Started: f.started, Observe: func(method string, r agentbridge.Receipt) {
		if r.RemoteError != nil {
			t.Logf("%s: %s", method, r.OriginalResponse())
		}
	}}).OpenManaged(context.Background(), 10101, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	reads := s.DataReads()
	ctx := context.Background()
	first, e := reads.Loader(ctx, s.profileID, c.Database, "NativeTypes99", 0, 2)
	if e != nil {
		t.Fatal(e)
	}
	if len(first.Rows) != 2 || !first.HasMore || !first.StableOrder || !*first.Editable || first.Rows[0][0].Value.Text != "2" || first.Rows[1][0].Value.Text != "3" || first.Rows[0][3].Value.Kind != contract.Binary || first.Rows[0][3].Value.Bytes == nil || len(first.Rows[0][3].Value.Bytes) != 0 || first.Rows[1][3].Value.Kind != contract.Null {
		t.Fatal("first page identities/empty/null", first)
	}
	last, e := reads.Loader(ctx, s.profileID, c.Database, "NativeTypes99", 2, 2)
	if e != nil {
		t.Fatal(e)
	}
	if len(last.Rows) != 1 || last.HasMore || last.Rows[0][0].Value.Text != "9223372036854775807" || last.Rows[0][1].Value.Text != "123456789012345678901234567890.12345678" || !last.Rows[0][3].Truncated || len(last.Rows[0][3].Value.Bytes) != 1024 || !last.Rows[0][4].Truncated || !utf8.ValidString(last.Rows[0][4].Value.Text) {
		t.Fatal("last page typed previews", last)
	}
	blob := make([]byte, 1<<20)
	for i := range blob {
		blob[i] = byte(i)
	}
	digest := sha256.Sum256(blob)
	if last.RowSnapshots[0] == nil || last.RowSnapshots[0].Fingerprints[3] == nil || *last.RowSnapshots[0].Fingerprints[3] != hex.EncodeToString(digest[:]) {
		t.Fatal("complete blob fingerprint", last.RowSnapshots)
	}
	full, e := reads.RowReader(ctx, s.profileID, c.Database, "NativeTypes99", *first.RowRefs[0])
	if e != nil {
		t.Fatal(e)
	}
	if full.Snapshot.Mode != "values" || full.Snapshot.Metadata != first.RowSnapshots[0].Metadata || full.Values["binary"].Kind != contract.Binary || full.Values["binary"].Bytes == nil {
		t.Fatal("complete small row", full)
	}
	if _, e = reads.RowReader(ctx, s.profileID, c.Database, "NativeTypes99", *last.RowRefs[0]); !errors.Is(e, contract.ErrDataEditLimit) {
		t.Fatal("combined row bound", e)
	}
	chunk, e := reads.Chunk(ctx, s.profileID, c.Database, "NativeTypes99", "binary", *last.RowRefs[0], 1048500, 1024)
	if e != nil || !chunk.Binary || chunk.HasMore || chunk.TotalUnits != 1<<20 || chunk.Text != "0x"+hex.EncodeToString(blob[1048500:]) {
		t.Fatal("last binary chunk", chunk, e)
	}
	text, e := reads.Chunk(ctx, s.profileID, c.Database, "NativeTypes99", "note", *last.RowRefs[0], 0, 1024)
	if e != nil || !utf8.ValidString(text.Text) || len(text.Text) > 1024 || !text.HasMore || text.NextOffset != int64(len(text.Text)) {
		t.Fatal("UTF8 chunk", text, e)
	}
	if _, e = reads.Chunk(ctx, s.profileID, c.Database, "NativeTypes99", "note", *last.RowRefs[0], 1, 1024); !errors.Is(e, connections.ErrInvalid) {
		t.Fatal("split UTF8 offset admitted", e)
	}
	if count, e := reads.Count(ctx, s.profileID, c.Database, "NativeTypes99"); e != nil || count != 3 {
		t.Fatal("exact count", count, e)
	}
	filtered, e := reads.AdvancedLoader(ctx, s.profileID, c.Database, "NativeTypes99", contract.DataOptions{Limit: 10, FilterColumn: "text", FilterMode: "contains", FilterValue: "猫", SortColumn: "id", SortDescending: true})
	if e != nil || len(filtered.Rows) != 1 || strings.Contains(filtered.QuerySQL, "猫") {
		t.Fatal("filter/sort/privacy", filtered, e)
	}
	if page, e := reads.Loader(ctx, s.profileID, c.Database, " Child%100", 0, 10); !errors.Is(e, contract.ErrUnsupported) || page != nil {
		t.Fatal("array table guessed", page, e)
	}
	wrong := *first.RowRefs[0]
	wrong.Object.ProfileID++
	if _, e = reads.RowReader(ctx, s.profileID, c.Database, "NativeTypes99", wrong); !errors.Is(e, connections.ErrInvalid) {
		t.Fatal("foreign row admitted", e)
	}
	if _, e = reads.Loader(ctx, s.profileID+1, c.Database, "NativeTypes99", 0, 10); !errors.Is(e, connections.ErrInvalid) {
		t.Fatal("foreign profile admitted", e)
	}
	q, e := s.ReserveQuery(101)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Release()
	for _, sql := range []string{
		`CREATE TABLE "Read101" ("id" INTEGER NOT NULL,"text" VARCHAR(30) CHARACTER SET UTF8 COLLATE UNICODE_CI_AI,"fixed" CHAR(8) CHARACTER SET UTF8,"float" DOUBLE PRECISION,"tz" TIMESTAMP WITH TIME ZONE,CONSTRAINT "PK101" PRIMARY KEY ("id"))`,
		`INSERT INTO "Read101" VALUES (1,'aA  猫','猫',1.2345678901234567,TIMESTAMP '2026-11-29 12:34:56.7891 Asia/Shanghai')`,
		`INSERT INTO "Read101" VALUES (2,'100%_~猫','a',0.99999999999999989,TIMESTAMP '2026-11-29 12:34:56.7891 +08:00')`,
		`CREATE VIEW "ReadView101" AS SELECT "id","text" FROM "Read101"`,
		`CREATE TABLE "UnsafeKey101" ("id" INTEGER,"text" VARCHAR(10),UNIQUE("id"))`,
		`INSERT INTO "UnsafeKey101" VALUES (NULL,'a')`,
	} {
		if _, e = q.Execute(ctx, c.Database, sql); e != nil {
			t.Fatal(sql, e)
		}
	}
	typed, e := reads.Loader(ctx, s.profileID, c.Database, "Read101", 0, 10)
	if e != nil {
		t.Fatal(e)
	}
	if len(typed.Rows) != 2 || typed.Rows[0][3].Value.Text != "1.2345678901234567" || typed.Rows[0][2].Value.Text != "猫       " || !strings.Contains(typed.Rows[0][4].Value.Text, "Asia/Shanghai") {
		t.Fatal("native scalar identity", typed.Rows)
	}
	escaped, e := reads.AdvancedLoader(ctx, s.profileID, c.Database, "Read101", contract.DataOptions{Limit: 10, FilterColumn: "text", FilterMode: "contains", FilterValue: "%_~"})
	if e != nil || len(escaped.Rows) != 1 || escaped.Rows[0][0].Value.Text != "2" {
		t.Fatal("escaped wildcard filter", escaped, e)
	}

	literal, e := reads.AdvancedLoader(ctx, s.profileID, c.Database, "Read101", contract.DataOptions{Limit: 10, FilterColumn: "text", FilterMode: "equal", FilterValue: "x' OR 1=1 --"})
	if e != nil || len(literal.Rows) != 0 {
		t.Fatal("filter escaped literal", e)
	}
	for _, options := range []contract.DataOptions{{Limit: 10, UseKeyset: true}, {Limit: 10, SortColumn: "missing"}, {Limit: 10, FilterColumn: "float", FilterMode: "equal", FilterValue: "1"}, {Limit: 10, FilterColumn: "text", FilterMode: "unknown", FilterValue: "x"}} {
		if page, e := reads.AdvancedLoader(ctx, s.profileID, c.Database, "Read101", options); e == nil || page != nil {
			t.Fatal("unsupported data operation admitted", options)
		}
	}
	before := *typed.RowSnapshots[0].Fingerprints[1]
	if _, e = q.Execute(ctx, c.Database, `UPDATE "Read101" SET "text"='Aa  猫' WHERE "id"=1`); e != nil {
		t.Fatal(e)
	}
	fresh, e := reads.RowReader(ctx, s.profileID, c.Database, "Read101", *typed.RowRefs[0])
	if e != nil || before == *fresh.Snapshot.Fingerprints[1] {
		t.Fatal("collation hid original byte change", fresh, e)
	}
	view, e := reads.Loader(ctx, s.profileID, c.Database, "ReadView101", 0, 10)
	if e != nil || view.StableOrder || *view.Editable || view.RowRefs[0] != nil {
		t.Fatal("view identity", view, e)
	}
	unsafe, e := reads.Loader(ctx, s.profileID, c.Database, "UnsafeKey101", 0, 10)
	if e != nil || unsafe.StableOrder || unsafe.RowRefs[0] != nil {
		t.Fatal("nullable key admitted", unsafe, e)
	}

	for _, sql := range []string{
		`CREATE TABLE "PartialKey101" ("id" INTEGER NOT NULL,"included" INTEGER)`,
		`CREATE UNIQUE INDEX "PartialOnly101" ON "PartialKey101"("id") WHERE "included"=1`,
		`INSERT INTO "PartialKey101" VALUES(1,0)`, `INSERT INTO "PartialKey101" VALUES(1,0)`,
		`CREATE TABLE "TextKey101" ("key" VARCHAR(30) CHARACTER SET UTF8 PRIMARY KEY,"data" VARCHAR(30) CHARACTER SET UTF8)`,
		`INSERT INTO "TextKey101" VALUES('猫'';%_~','原始')`,
		`CREATE TABLE "BinaryKey101" ("key" VARBINARY(8) PRIMARY KEY,"data" INTEGER)`,
		`INSERT INTO "BinaryKey101" VALUES(X'00FF80',7)`,
	} {
		if _, e = q.Execute(ctx, c.Database, sql); e != nil {
			t.Fatal(sql, e)
		}
	}
	partial, e := reads.Loader(ctx, s.profileID, c.Database, "PartialKey101", 0, 10)
	if e != nil || partial.StableOrder || partial.RowRefs[0] != nil || len(partial.Rows) != 2 {
		t.Fatal("partial unique index admitted", partial, e)
	}
	for _, table := range []string{"TextKey101", "BinaryKey101"} {
		page, e := reads.Loader(ctx, s.profileID, c.Database, table, 0, 10)
		if e != nil || !page.StableOrder || page.RowRefs[0] == nil {
			t.Fatal(table, e)
		}
		row, e := reads.RowReader(ctx, s.profileID, c.Database, table, *page.RowRefs[0])
		if e != nil || row.Snapshot.Ref.Object != page.Object {
			t.Fatal("native key read", table, e)
		}
	}

	for _, sql := range []string{
		`CREATE TABLE "Temporal101" ("id" INTEGER PRIMARY KEY,"date" DATE,"time" TIME,"stamp" TIMESTAMP,"zone" TIME WITH TIME ZONE,"number" DECFLOAT(34))`,
		`INSERT INTO "Temporal101" VALUES (1,DATE '0001-01-01',TIME '23:59:59.9999',TIMESTAMP '9999-12-31 23:59:59.9999',TIME '12:34:56.7891 Asia/Shanghai',CAST('1.234567890123456789012345678901234E+500' AS DECFLOAT(34)))`,
		`CREATE TABLE "Limit101" ("id" INTEGER PRIMARY KEY,"bytes" BLOB SUB_TYPE BINARY)`,
	} {
		if _, e = q.Execute(ctx, c.Database, sql); e != nil {
			t.Fatal(sql, e)
		}
	}
	temporal, e := reads.Loader(ctx, s.profileID, c.Database, "Temporal101", 0, 10)
	if e != nil {
		t.Fatal(e)
	}
	for index, want := range map[int]string{1: "0001-01-01", 2: "23:59:59.9999", 3: "9999-12-31 23:59:59.9999", 4: "12:34:56.7891 Asia/Shanghai", 5: "1.234567890123456789012345678901234E+500"} {
		if temporal.Rows[0][index].Value.Text != want {
			t.Fatal("temporal/decfloat loss", index, temporal.Rows[0][index])
		}
	}
	var sql strings.Builder
	sql.WriteString(`INSERT INTO "Limit101" VALUES(1,`)
	for left := contract.DataEditMaxBytes - 1; left > 0; {
		size := min(left, 4096)
		if left != contract.DataEditMaxBytes-1 {
			sql.WriteString("||")
		}
		sql.WriteString("CAST(X'")
		sql.WriteString(strings.Repeat("ff", size))
		sql.WriteString("' AS BLOB SUB_TYPE BINARY)")
		left -= size
	}
	sql.WriteString(")")
	if _, e = q.Execute(ctx, c.Database, sql.String()); e != nil {
		t.Fatal("native exact-size seed", e)
	}
	limitPage, e := reads.Loader(ctx, s.profileID, c.Database, "Limit101", 0, 1)
	if e != nil {
		t.Fatal(e)
	}
	exact, e := reads.RowReader(ctx, s.profileID, c.Database, "Limit101", *limitPage.RowRefs[0])
	if e != nil || len(exact.Values["bytes"].Bytes) != contract.DataEditMaxBytes-1 || !bytes.Equal(exact.Values["bytes"].Bytes, bytes.Repeat([]byte{255}, contract.DataEditMaxBytes-1)) {
		t.Fatal("exact combined 1MiB read", e)
	}
	if _, e = q.Execute(ctx, c.Database, `UPDATE "Limit101" SET "bytes"="bytes"||CAST(X'ff' AS BLOB SUB_TYPE BINARY) WHERE "id"=1`); e != nil {
		t.Fatal(e)
	}
	if _, e = reads.RowReader(ctx, s.profileID, c.Database, "Limit101", *limitPage.RowRefs[0]); !errors.Is(e, contract.ErrDataEditLimit) {
		t.Fatal("one byte over combined limit admitted", e)
	}
	// A data read retains one original workload snapshot while another attachment
	// commits. It must not consume the reserved metadata slot or see a mixed row.
	e = s.withRead(ctx, func(ctx context.Context, original *ManagedSession) error {
		a, e := s.dataQuery(ctx, original, `SELECT "text" FROM "Read101" WHERE "id"=1`)
		if e != nil {
			return e
		}
		if _, e = q.Execute(ctx, c.Database, `UPDATE "Read101" SET "text"='changed later' WHERE "id"=1`); e != nil {
			return e
		}
		b, e := s.dataQuery(ctx, original, `SELECT "text" FROM "Read101" WHERE "id"=1`)
		if e != nil {
			return e
		}
		if !bytes.Equal([]byte(a[0][0].Text), []byte(b[0][0].Text)) {
			t.Fatal("data snapshot changed")
		}

		// With query + data read + parked workload occupying every workload slot,
		// metadata still opens; another data read times out before dispatch.
		parked, _, e := s.process.OpenSession(ctx, false)
		if e != nil {
			return e
		}
		defer parked.Close()
		cancelled, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
		defer cancel()
		if _, e = reads.Count(cancelled, s.profileID, c.Database, "Read101"); !errors.Is(e, context.DeadlineExceeded) {
			t.Fatal("read consumed metadata reserve", e)
		}
		receipt, e := original.Call(ctx, "execute_query", map[string]any{"sql": `UPDATE "Read101" SET "text"='must reject' WHERE "id"=1`, "maxRows": 1})
		if e == nil || receipt.RemoteError == nil || receipt.RemoteError.SQLState != "25006" {
			t.Fatal("workload read snapshot accepted write", e)
		}
		metadata, _, e := s.process.OpenSession(ctx, true)
		if e != nil {
			return e
		}
		_, e = metadata.Close()
		if e != nil {
			return e
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	f.evidence(t, "data101.json", map[string]any{"first": first, "last": last, "typed": typed, "field_chunk": chunk, "text_chunk": text, "full_small_row": full, "complete_hash_verified": true, "exact_combined_read_bytes": contract.DataEditMaxBytes, "one_byte_over_limit_rejected": true, "temporal": temporal, "collation_change_detected": true, "read_only": true})
}

func TestFirebirdNativeDataCancellationWaitsForOriginalExecutor(t *testing.T) {
	f, store, c := fixture(t)
	var mu sync.Mutex
	var receipts []agentbridge.Receipt
	s, e := (Provider{Store: store, Started: f.started, Observe: func(method string, r agentbridge.Receipt) {
		if method == "data-page" {
			mu.Lock()
			receipts = append(receipts, r.Clone())
			mu.Unlock()
		}
	}}).OpenManaged(context.Background(), 10103, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	q, e := s.ReserveQuery(10103)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Release()
	for _, sql := range []string{
		`CREATE FUNCTION "SlowRead101" RETURNS BIGINT AS DECLARE VARIABLE I BIGINT; BEGIN I=0; WHILE(I<1000000000) DO I=I+1; RETURN I; END`,
		`CREATE VIEW "SlowView101" AS SELECT "SlowRead101"() AS "id" FROM RDB$DATABASE`,
	} {
		if _, e = q.Execute(context.Background(), c.Database, sql); e != nil {
			t.Fatal(e)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	type result struct {
		page *contract.DataPage
		err  error
	}
	done := make(chan result, 1)
	go func() {
		page, e := s.DataReads().Loader(ctx, s.profileID, c.Database, "SlowView101", 0, 1)
		done <- result{page, e}
	}()
	observed := false
	until := time.Now().Add(15 * time.Second)
	for time.Now().Before(until) {
		read, e := q.Execute(context.Background(), c.Database, `SELECT COUNT(*) FROM MON$STATEMENTS WHERE MON$STATE=1 AND MON$ATTACHMENT_ID<>CURRENT_CONNECTION AND MON$SQL_TEXT CONTAINING 'FROM "SlowView101"'`)
		if e != nil {
			t.Fatal(e)
		}
		if read.Sets[0].Rows[0][0].Text != "0" {
			observed = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !observed {
		t.Fatal("original data executor not observed on the server")
	}
	cancel()
	select {
	case r := <-done:
		if r.page != nil || !errors.Is(r.err, context.Canceled) {
			t.Fatal("cancelled data publication", r.err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("original data executor did not acknowledge cancellation")
	}
	mu.Lock()
	captured := append([]agentbridge.Receipt(nil), receipts...)
	mu.Unlock()
	if len(captured) != 1 || !captured[0].Dispatched || !captured[0].ExecutorAcknowledged || !captured[0].CancellationRequested {
		t.Fatal("missing original cancellation acknowledgement", captured)
	}
	if count, e := s.DataReads().Count(context.Background(), s.profileID, c.Database, "NativeTypes99"); e != nil || count != 3 {
		t.Fatal("read after original cancellation", count, e)
	}
	f.evidence(t, "data-cancel101.json", map[string]any{"original_executor_observed": observed, "original_receipt": captured[0], "no_partial_page": true, "new_read_after_acknowledgement": true})
}
