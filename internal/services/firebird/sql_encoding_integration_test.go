package firebird

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

func TestFirebirdNativeSQLTextEncodingRejectsLossBeforeExecution(t *testing.T) {
	f, store, config := fixture(t)
	ctx := context.Background()
	provider := Provider{Store: store, Started: f.started}
	admin, err := provider.OpenManaged(ctx, 12000, config, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	adminQuery, err := admin.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer adminQuery.Release()
	adminSQL := func(sql string) contract.SQLResult {
		t.Helper()
		v, e := adminQuery.Execute(ctx, config.Database, sql)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	type mode struct {
		charset, legacy, text string
		supplementary         bool
	}
	modes := []mode{{"UTF8", "", "中文😀", true}, {"GBK", "", "中文", false}, {"GB18030", "", "中文😀", true}, {"BIG5", "", "中文", false}, {"ISO8859_1", "", "café", false}, {"Cp1252", "", "café €", false}, {"ISO8859_1", "GBK", "中文", false}, {"ISO8859_1", "GB18030", "中文😀", true}, {"ISO8859_1", "BIG5", "中文", false}}
	var evidence []map[string]any
	for i, mode := range modes {
		name := fmt.Sprintf("ENCODING120_%d", i)
		columnCharset := "UTF8"
		if mode.legacy != "" {
			columnCharset = "ISO8859_1"
		}
		adminSQL("CREATE TABLE " + name + "(ID INTEGER PRIMARY KEY,TXT VARCHAR(80) CHARACTER SET " + columnCharset + ")")
		c := config
		c.Charset = mode.charset
		c.DataCharset = mode.legacy
		s, e := provider.OpenManaged(ctx, 12001+int64(i), c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
		if e != nil {
			t.Fatal(e)
		}
		q, e := s.ReserveQuery(1)
		if e != nil {
			t.Fatal(e)
		}
		query := func(sql string) contract.SQLResult {
			t.Helper()
			v, e := q.Execute(ctx, c.Database, sql)
			if e != nil {
				t.Fatal(e)
			}
			return v
		}
		attachment := query("SELECT CURRENT_CONNECTION FROM RDB$DATABASE").Sets[0].Rows[0][0].Text
		query("INSERT INTO " + name + " VALUES(1," + sqltext.Literal(mode.text) + ")")
		if query("SELECT TXT FROM " + name + " WHERE ID=1").Sets[0].Rows[0][0].Text != mode.text {
			t.Fatal("representable original text changed", mode.charset, mode.legacy)
		}
		outside := "outside 😀 𐀀"
		result, e := q.Execute(ctx, c.Database, "INSERT INTO "+name+" VALUES(2,"+sqltext.Literal(outside)+")")
		if mode.supplementary {
			if e != nil || query("SELECT TXT FROM " + name + " WHERE ID=2").Sets[0].Rows[0][0].Text != outside {
				t.Fatal("representable supplementary text rejected", mode.charset, mode.legacy, e)
			}
		} else if !errors.Is(e, ErrSQLTextEncoding) || len(result.Steps) != 1 || result.Steps[0].State != "not_started" || result.Steps[0].Error != ErrSQLTextEncoding.Error() {
			t.Fatal("lossy SQL query accepted", mode.charset, mode.legacy, e)
		}
		if !mode.supplementary {
			var original []writeReceipt
			var remote *agentbridge.RemoteError
			if json.Unmarshal([]byte(result.NativeJSON), &original) != nil || len(original) != 1 || !errors.As(e, &remote) || remote.OperationOutcome != "not_started" || !strings.Contains(string(original[0].Original), sqlTextEncodingRejection) {
				t.Fatal("query result lost the original rejection envelope or typed classification")
			}
			saved := result.NativeJSON
			partial, partialError := q.Execute(ctx, c.Database, "SELECT 7 FROM RDB$DATABASE; INSERT INTO "+name+" VALUES(31,"+sqltext.Literal(outside)+"); INSERT INTO "+name+" VALUES(32,'unsent')")
			if !errors.Is(partialError, ErrSQLTextEncoding) || len(partial.Steps) != 3 || partial.Steps[0].State != "completed" || partial.Steps[1].State != "not_started" || partial.Steps[2].State != "not_started" || json.Unmarshal([]byte(partial.NativeJSON), &original) != nil || len(original) != 2 || original[0].Receipt.RemoteError != nil || original[1].Receipt.RemoteError == nil || result.NativeJSON != saved {
				t.Fatal("partial SQL lost distinct completed, rejected and unsent receipts", partialError)
			}
			if adminSQL("SELECT COUNT(*) FROM " + name + " WHERE ID IN(31,32)").Sets[0].Rows[0][0].Text != "0" {
				t.Fatal("rejected SQL or unsent suffix wrote a row")
			}
			if invalid, e := q.Execute(ctx, c.Database, "SELECT '"); e == nil || invalid.NativeJSON != "" {
				t.Fatal("local parse rejection reused an earlier native receipt")
			}
			if _, e := q.Execute(ctx, c.Database, "SELECT MISSING_ENCODING120 FROM RDB$DATABASE"); e == nil || errors.Is(e, ErrSQLTextEncoding) || strings.Contains(e.Error(), "MISSING_ENCODING120") {
				t.Fatal("unrelated native error was mislabeled or leaked original text", e)
			}
		}
		if query("SELECT CURRENT_CONNECTION FROM RDB$DATABASE").Sets[0].Rows[0][0].Text != attachment {
			t.Fatal("query rejection replaced original attachment")
		}
		query("INSERT INTO " + name + " VALUES(3,'after')")
		var receipts []agentbridge.Receipt
		if !mode.supplementary {
			native := openNative(t, s.process, false)
			nativeAttachment := nativeScalar(t, native, "SELECT CURRENT_CONNECTION FROM RDB$DATABASE")
			reject := func(method string, params any) {
				t.Helper()
				r, e := native.Call(ctx, method, params)
				if e == nil || !r.ExecutorAcknowledged || r.RemoteError == nil || r.RemoteError.OperationOutcome != "not_started" || r.RemoteError.SessionDisposition != "keep" || r.RemoteError.Retryable || strings.Contains(string(r.OriginalResponse()), outside) {
					t.Fatal("encoding rejection lacks original not-started receipt", method, e, r.RemoteError)
				}
				receipts = append(receipts, r)
				if nativeScalar(t, native, "SELECT CURRENT_CONNECTION FROM RDB$DATABASE") != nativeAttachment {
					t.Fatal("rejection changed original physical executor")
				}
			}
			for _, method := range []string{"execute_query", "execute_query_page", "start_table_read"} {
				reject(method, map[string]any{"sql": "SELECT " + sqltext.Literal(outside) + " FROM RDB$DATABASE", "pageSize": 1, "maxRows": 1})
			}
			for _, method := range []string{"execute_transaction", "execute_batch"} {
				reject(method, map[string]any{"statements": []string{"INSERT INTO " + name + " VALUES(11,'before')", "INSERT INTO " + name + " VALUES(12," + sqltext.Literal(outside) + ")"}})
				if adminSQL("SELECT COUNT(*) FROM " + name + " WHERE ID IN(11,12)").Sets[0].Rows[0][0].Text != "0" {
					t.Fatal("rejected batch executed a valid prefix", method)
				}
			}
			nativeCall(t, native, "begin_manual_transaction", nil)
			nativeSQL(t, native, "INSERT INTO "+name+" VALUES(20,'manual')")
			reject("execute_query", map[string]any{"sql": "INSERT INTO " + name + " VALUES(21," + sqltext.Literal(outside) + ")"})
			if nativeScalar(t, native, "SELECT COUNT(*) FROM "+name+" WHERE ID=20") != "1" || adminSQL("SELECT COUNT(*) FROM " + name + " WHERE ID IN(20,21)").Sets[0].Rows[0][0].Text != "0" {
				t.Fatal("encoding rejection changed original transaction")
			}
			nativeCall(t, native, "rollback_manual_transaction", nil)
			if _, e = native.Close(); e != nil {
				t.Fatal(e)
			}
		}
		rows := adminSQL("SELECT ID,TXT,HEX_ENCODE(CAST(TXT AS VARBINARY(320))) FROM " + name + " ORDER BY ID")
		want := 2
		if mode.supplementary {
			want = 3
		}
		if len(rows.Sets[0].Rows) != want {
			t.Fatal("rejected request left unexpected native rows", mode.charset, mode.legacy)
		}
		evidence = append(evidence, map[string]any{"charset": mode.charset, "data_charset": mode.legacy, "representable_input": mode.text, "supplementary_representable": mode.supplementary, "original_query_attachment_preserved": true, "batch_prefix_not_executed": !mode.supplementary, "manual_transaction_retained": !mode.supplementary, "rejection_receipts": receipts, "stored": rows})
		q.Release()
		if e = s.Close(); e != nil {
			t.Fatal(e)
		}
	}
	f.evidence(t, "sql-encoding120.json", evidence)
}
