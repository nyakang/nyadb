package dynamodb

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func executionFixture(t *testing.T) nativeFixture {
	t.Helper()
	if os.Getenv("NYADB_DYNAMODB_EXECUTION_IT") != "1" {
		t.Skip("owned execution fixture required")
	}
	return valuesFixture(t)
}
func dbxText(t *testing.T, op, table string, key, item, filter, order any) string {
	t.Helper()
	source := "DBX DYNAMODB " + op + "\ntable: " + strconv.Quote(table) + "\n"
	for _, pair := range []struct {
		name  string
		value any
	}{{"key", key}, {"item", item}, {"filter", filter}, {"sort", order}} {
		if pair.value != nil {
			raw, e := json.MarshalIndent(pair.value, "", "  ")
			if e != nil {
				t.Fatal(e)
			}
			source += pair.name + ": " + string(raw) + "\n"
		}
	}
	return source
}
func execute178(t *testing.T, c *Client, source string, limit int) ExecutionResult {
	t.Helper()
	r, e := c.ExecuteStatement(t.Context(), source, limit)
	if e != nil {
		f := fixture(t)
		saveEvidence(t, f, "native-execution178-failure-"+strings.ReplaceAll(t.Name(), "/", "_"), r)
		t.Fatal("native execution", e)
	}
	return r
}
func resultKeys178(t *testing.T, r ExecutionResult) []int {
	t.Helper()
	out := []int{}
	for _, raw := range r.Documents {
		var doc map[string]any
		if decodeNativeJSON(raw, &doc, DocumentLimit) != nil {
			t.Fatal("document projection")
		}
		n, ok := doc["sk"].(json.Number)
		if !ok {
			t.Fatal("typed sort key", doc["sk"])
		}
		i, e := strconv.Atoi(string(n))
		if e != nil {
			t.Fatal(e)
		}
		out = append(out, i)
	}
	return out
}

func TestDynamoDBNativeExecutionGrammarAndMutations(t *testing.T) {
	f := executionFixture(t)
	c, e := Open(t.Context(), config(f), f.Secret, f.Token)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	q := func(s string) string { return strings.ReplaceAll(s, "TABLE", `"`+f.Table+`"`) }
	insert := execute178(t, c, q(`INSERT INTO TABLE VALUE {'pk':'partiql178','sk':9007199254740993,'_id':'native user id','amount':12345678901234567890.123456789012345678}`), 10)
	if insert.ReadOnly || insert.AffectedRows != -1 || len(insert.Receipts) != 1 || insert.Receipts[0].WriteOutcomeUnknown {
		t.Fatal("PartiQL mutation receipt/count")
	}
	duplicate, e := c.ExecuteStatement(t.Context(), q(`INSERT INTO TABLE VALUE {'pk':'partiql178','sk':9007199254740993}`), 10)
	var native *NativeError
	if !errors.As(e, &native) || (native.Code != "DuplicateItemException" && native.Code != "DuplicateItem") || duplicate.Receipts[0].WriteOutcomeUnknown || !c.Alive() {
		t.Fatal("native PartiQL duplicate classification", e)
	}
	read := execute178(t, c, q(`SELECT * FROM TABLE WHERE "pk"='partiql178' AND "sk"=9007199254740993`), 10)
	if !read.ReadOnly || len(read.Documents) != 1 || !bytes.Contains(read.Documents[0], []byte(`12345678901234567890.123456789012345678`)) {
		t.Fatal("PartiQL exact document")
	}
	conditionRejected, conditionError := c.ExecuteStatement(t.Context(), q(`UPDATE TABLE SET "_id"='should not apply' WHERE "pk"='partiql178' AND "sk"=9007199254740993 AND "_id"='foreign'`), 10)
	if !errors.As(conditionError, &native) || (native.Code != "ConditionalCheckFailed" && native.Code != "ConditionalCheckFailedException") || conditionRejected.Receipts[0].WriteOutcomeUnknown || !c.Alive() {
		saveEvidence(t, f, "native-execution178-condition-failure", conditionRejected)
		t.Fatal("native PartiQL conditional rejection", conditionError)
	}
	unchanged := execute178(t, c, q(`SELECT * FROM TABLE WHERE "pk"='partiql178' AND "sk"=9007199254740993`), 10)
	if len(unchanged.Documents) != 1 || !typedEqual(unchanged.Documents[0], read.Documents[0]) {
		t.Fatal("rejected PartiQL update changed original")
	}
	updated := execute178(t, c, q(`UPDATE TABLE SET "_id"='updated; user id' WHERE "pk"='partiql178' AND "sk"=9007199254740993 RETURNING ALL NEW *`), 10)
	if len(updated.Documents) != 1 || !bytes.Contains(updated.Documents[0], []byte(`updated; user id`)) {
		t.Fatal("PartiQL returned document")
	}
	parameters := nativeRequest(t, "ExecuteStatement", map[string]any{"Statement": q(`SELECT * FROM TABLE WHERE "pk"=? AND "sk"=?`), "Parameters": []any{map[string]string{"S": "partiql178"}, map[string]string{"N": "9007199254740993"}}, "ConsistentRead": true})
	parameterRead, e := c.ExecutePartiQL(t.Context(), parameters, 10)
	if e != nil || len(parameterRead.Documents) != 1 {
		t.Fatal("typed PartiQL parameters", e)
	}
	deleted := execute178(t, c, q(`DELETE FROM TABLE WHERE "pk"='partiql178' AND "sk"=9007199254740993 RETURNING ALL OLD *`), 10)
	if len(deleted.Documents) != 1 || deleted.ReadOnly {
		t.Fatal("PartiQL delete original")
	}
	missing := execute178(t, c, q(`SELECT * FROM TABLE WHERE "pk"='partiql178' AND "sk"=9007199254740993`), 10)
	if len(missing.Documents) != 0 {
		t.Fatal("PartiQL native delete not applied")
	}
	key := map[string]any{"pk": "dbx178", "sk": json.Number("9007199254740993")}
	item := map[string]any{"pk": "dbx178", "sk": tagged("number", "9007199254740993"), "_id": "real original _id", "binary": tagged("binary", "AP+A"), "amount": tagged("number", "12345678901234567890.123456789012345678")}
	dbxInsert := execute178(t, c, dbxText(t, "INSERT ITEM", f.Table, key, item, nil, nil), 10)
	if dbxInsert.AffectedRows != 1 {
		t.Fatal("conditional DBX insert count")
	}
	dbxDuplicate, e := c.ExecuteStatement(t.Context(), dbxText(t, "INSERT ITEM", f.Table, key, item, nil, nil), 10)
	if !errors.As(e, &native) || native.Code != "ConditionalCheckFailedException" || dbxDuplicate.Receipts[len(dbxDuplicate.Receipts)-1].WriteOutcomeUnknown {
		t.Fatal("DBX duplicate outcome", e)
	}
	item["_id"] = "updated original _id"
	dbxPut := execute178(t, c, dbxText(t, "PUT ITEM", f.Table, key, item, nil, nil), 10)
	item["pk"] = "dbx178_moved"
	moved := execute178(t, c, dbxText(t, "PUT ITEM", f.Table, key, item, nil, nil), 10)
	if moved.AffectedRows != 1 || moved.Receipts[len(moved.Receipts)-1].Request.Operation != "TransactWriteItems" {
		t.Fatal("native atomic key migration")
	}
	old := nativeDo(t, c, "GetItem", map[string]any{"TableName": f.Table, "Key": key177("dbx178", "9007199254740993"), "ConsistentRead": true})
	if len(object(old.Body)["Item"]) != 0 {
		t.Fatal("migrated key still exists")
	}
	movedKey := map[string]any{"pk": "dbx178_moved", "sk": tagged("number", "9007199254740993")}
	actual := nativeDo(t, c, "GetItem", map[string]any{"TableName": f.Table, "Key": key177("dbx178_moved", "9007199254740993"), "ConsistentRead": true})
	if !bytes.Contains(actual.Body, []byte(`updated original _id`)) {
		t.Fatal("DBX lost user _id")
	}
	conflictKey := map[string]any{"pk": "dbx178_conflict", "sk": 1}
	conflictItem := map[string]any{"pk": "dbx178_conflict", "sk": 1, "value": "retain"}
	execute178(t, c, dbxText(t, "INSERT ITEM", f.Table, conflictKey, conflictItem, nil, nil), 10)
	conflict, e := c.ExecuteStatement(t.Context(), dbxText(t, "PUT ITEM", f.Table, conflictKey, item, nil, nil), 10)
	if !errors.As(e, &native) || native.Code != "TransactionCanceledException" || conflict.Receipts[len(conflict.Receipts)-1].WriteOutcomeUnknown {
		t.Fatal("migration conflict classification", e)
	}
	retained := nativeDo(t, c, "GetItem", map[string]any{"TableName": f.Table, "Key": key177("dbx178_conflict", "1"), "ConsistentRead": true})
	if !bytes.Contains(retained.Body, []byte(`retain`)) {
		t.Fatal("migration conflict changed old record")
	}
	dbxDeleted := execute178(t, c, dbxText(t, "DELETE ITEM", f.Table, movedKey, nil, nil, nil), 10)
	if dbxDeleted.AffectedRows != 1 {
		t.Fatal("delete count")
	}
	dbxAbsent := execute178(t, c, dbxText(t, "DELETE ITEM", f.Table, movedKey, nil, nil, nil), 10)
	if dbxAbsent.AffectedRows != 0 {
		t.Fatal("absent delete fabricated affected row")
	}
	for _, source := range []string{q(`SELECT * FROM TABLE; DELETE FROM TABLE WHERE "pk"='dbx178_conflict' AND "sk"=1`), "DBX DYNAMODB SCAN\ntable: \"native175\"\ntable: \"foreign\"", "DBX DYNAMODB INSERT ITEM\ntable: \"native175\"\nkey: {}\nitem: {}\nfilter: {}"} {
		r, e := c.ExecuteStatement(t.Context(), source, 10)
		if e == nil || len(r.Receipts) != 0 {
			t.Fatal("invalid or multiple statement reached server", e)
		}
	}
	saveEvidence(t, f, "native-execution178-language", map[string]any{"insert": insert, "duplicate": duplicate, "condition_rejected": conditionRejected, "condition_unchanged": unchanged, "read": read, "update": updated, "parameters": parameterRead, "delete": deleted, "absent": missing, "dbx_insert": dbxInsert, "dbx_duplicate": dbxDuplicate, "dbx_replace": dbxPut, "dbx_move": moved, "old_absent": old, "moved_read": actual, "migration_conflict": conflict, "retained": retained, "dbx_delete": dbxDeleted, "dbx_absent_delete": dbxAbsent, "no_fabricated_partiql_count": true})
}

func TestDynamoDBNativeExecutionFiltersAndPagination(t *testing.T) {
	f := executionFixture(t)
	c, e := Open(t.Context(), config(f), f.Secret, f.Token)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	for n := 1; n <= 4; n++ {
		item := map[string]any{"pk": "filters178", "sk": n, "gpk": "filters178", "score": n, "title": fmt.Sprintf("row%d 中文", n), "nested": map[string]any{"score": n}, "tags": tagged("stringSet", []any{"shared", "tag" + strconv.Itoa(n)})}
		if n == 4 {
			item["optional"] = true
		}
		execute178(t, c, dbxText(t, "INSERT ITEM", f.Table, map[string]any{"pk": "filters178", "sk": n}, item, nil, nil), 10)
	}
	cases := []struct {
		name  string
		extra map[string]any
		ids   []int
	}{
		{"eq", map[string]any{"score": map[string]any{"$eq": 2}}, []int{2}}, {"ne", map[string]any{"score": map[string]any{"$ne": 2}}, []int{1, 3, 4}},
		{"gt", map[string]any{"score": map[string]any{"$gt": 2}}, []int{3, 4}}, {"gte", map[string]any{"score": map[string]any{"$gte": 2}}, []int{2, 3, 4}},
		{"lt", map[string]any{"score": map[string]any{"$lt": 3}}, []int{1, 2}}, {"lte", map[string]any{"score": map[string]any{"$lte": 3}}, []int{1, 2, 3}},
		{"between", map[string]any{"sk": map[string]any{"$between": []any{2, 3}}}, []int{2, 3}}, {"in", map[string]any{"score": map[string]any{"$in": []any{1, 4}}}, []int{1, 4}},
		{"contains", map[string]any{"title": map[string]any{"$contains": "2 中文"}}, []int{2}}, {"not_contains", map[string]any{"title": map[string]any{"$notContains": "2 中文"}}, []int{1, 3, 4}},
		{"prefix", map[string]any{"title": map[string]any{"$beginsWith": "row3"}}, []int{3}}, {"exists", map[string]any{"optional": map[string]any{"$exists": true}}, []int{4}},
		{"absent", map[string]any{"optional": map[string]any{"$exists": false}}, []int{1, 2, 3}}, {"regex_literal", map[string]any{"title": map[string]any{"$regex": "row1", "$options": ""}}, []int{1}},
		{"not_regex_literal", map[string]any{"title": map[string]any{"$not": map[string]any{"$regex": "row1"}}}, []int{2, 3, 4}},
		{"nested", map[string]any{"nested.score": 3}, []int{3}}, {"set_contains", map[string]any{"tags": map[string]any{"$contains": "tag2"}}, []int{2}},
		{"or_precedence", map[string]any{"$or": []any{map[string]any{"score": 1}, map[string]any{"score": 4}}}, []int{1, 4}},
	}
	results := map[string]ExecutionResult{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			filter := map[string]any{"pk": "filters178"}
			for k, v := range tc.extra {
				filter[k] = v
			}
			result := execute178(t, c, dbxText(t, "QUERY / SCAN", f.Table, nil, nil, filter, nil), 10)
			ids := resultKeys178(t, result)
			sort.Ints(ids)
			if fmt.Sprint(ids) != fmt.Sprint(tc.ids) || result.Incomplete {
				t.Fatal("native filter differs", ids, tc.ids)
			}
			results[tc.name] = result
		})
	}
	index := execute178(t, c, dbxText(t, "SCAN", f.Table, nil, nil, map[string]any{"$index": "by_group", "gpk": "filters178"}, map[string]int{"sk": -1}), 10)
	if fmt.Sprint(resultKeys178(t, index)) != "[4 3 2 1]" {
		t.Fatal("native DBX index ordering")
	}
	page := execute178(t, c, dbxText(t, "SCAN", f.Table, nil, nil, map[string]any{"pk": "filters178"}, nil)+"limit: 2\n", 10)
	if !page.Incomplete || len(page.NextKey) == 0 || len(page.Documents) != 2 {
		t.Fatal("DBX first page")
	}
	continued := execute178(t, c, dbxText(t, "SCAN", f.Table, nil, nil, map[string]any{"pk": "filters178"}, nil)+"cursor: "+strconv.Quote(base64String178(page.NextKey))+"\n", 10)
	if fmt.Sprint(resultKeys178(t, continued)) != "[3 4]" {
		t.Fatal("DBX encoded cursor")
	}
	partiql := nativeRequest(t, "ExecuteStatement", map[string]any{"Statement": `SELECT * FROM "` + f.Table + `" WHERE "pk"=?`, "Parameters": []any{map[string]string{"S": "filters178"}}, "Limit": 1, "ConsistentRead": true})
	pages, e := c.ExecutePartiQL(t.Context(), partiql, 10)
	if e != nil || len(pages.Documents) != 4 || pages.Incomplete || len(pages.Receipts) < 4 {
		t.Fatal("native PartiQL token traversal", e, len(pages.Documents), len(pages.Receipts))
	}
	filtered := nativeRequest(t, "ExecuteStatement", map[string]any{"Statement": `SELECT * FROM "` + f.Table + `" WHERE "pk"=? AND "score"=?`, "Parameters": []any{map[string]string{"S": "filters178"}, map[string]string{"N": "4"}}, "Limit": 1})
	emptyPages, e := c.ExecutePartiQL(t.Context(), filtered, 10)
	if e != nil || len(emptyPages.Documents) != 1 || emptyPages.Incomplete {
		t.Fatal("PartiQL empty pages", e)
	}
	limited, e := c.ExecutePartiQL(t.Context(), partiql, 2)
	if e != nil || len(limited.Documents) != 2 || !limited.Incomplete {
		t.Fatal("PartiQL truncation not explicit", e)
	}
	invalid := []string{dbxText(t, "SCAN", f.Table, nil, nil, nil, map[string]int{"sk": 1}), dbxText(t, "SCAN", f.Table, nil, nil, map[string]any{"pk": "filters178"}, map[string]int{"score": 1}), dbxText(t, "SCAN", f.Table, nil, nil, map[string]any{"title": map[string]any{"$regex": "row", "$options": "i"}}, nil)}
	for _, source := range invalid {
		result, e := c.ExecuteStatement(t.Context(), source, 10)
		if e == nil || len(result.Receipts) != 1 || result.Receipts[0].Request.Operation != "DescribeTable" {
			t.Fatal("unsupported filter/sort sent to query", e)
		}
	}
	saveEvidence(t, f, "native-execution178-filters", map[string]any{"cases": results, "index": index, "page": page, "continued": continued, "partiql": pages, "partiql_empty": emptyPages, "partiql_limited": limited, "unsupported_semantics_rejected": true})
}

func base64String178(raw []byte) string { return base64.StdEncoding.EncodeToString(raw) }

func TestDynamoDBNativeExecutionWriteUncertainty(t *testing.T) {
	f := executionFixture(t)
	for _, family := range []string{"partiql_insert", "partiql_update", "partiql_delete", "dbx_replace", "dbx_move"} {
		for _, mode := range []string{"loss", "cancel", "close"} {
			t.Run(family+"_"+mode, func(t *testing.T) {
				id := "execution178_" + family + "_" + mode
				key := key177(id, "1")
				destination := key
				source := ""
				direct, e := Open(t.Context(), config(f), f.Secret, f.Token)
				if e != nil {
					t.Fatal(e)
				}
				defer direct.Close()
				if family != "partiql_insert" {
					item := key177(id, "1")
					item["value"] = map[string]string{"S": "before"}
					nativeDo(t, direct, "PutItem", map[string]any{"TableName": f.Table, "Item": item})
				}
				switch family {
				case "partiql_insert":
					source = fmt.Sprintf(`INSERT INTO "%s" VALUE {'pk':'%s','sk':1,'value':'after'}`, f.Table, id)
				case "partiql_update":
					source = fmt.Sprintf(`UPDATE "%s" SET "value"='after' WHERE "pk"='%s' AND "sk"=1`, f.Table, id)
				case "partiql_delete":
					source = fmt.Sprintf(`DELETE FROM "%s" WHERE "pk"='%s' AND "sk"=1`, f.Table, id)
				case "dbx_replace":
					source = dbxText(t, "PUT ITEM", f.Table, map[string]any{"pk": id, "sk": 1}, map[string]any{"pk": id, "sk": 1, "value": "after"}, nil, nil)
				case "dbx_move":
					destination = key177(id+"_moved", "1")
					source = dbxText(t, "PUT ITEM", f.Table, map[string]any{"pk": id, "sk": 1}, map[string]any{"pk": id + "_moved", "sk": 1, "value": "after"}, nil, nil)
				}
				var writes atomic.Int32
				var mu sync.Mutex
				var nativeReply []byte
				arrived, release := make(chan struct{}), make(chan struct{})
				var once sync.Once
				unblock := func() { once.Do(func() { close(release) }) }
				defer unblock()
				proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					raw, e := io.ReadAll(r.Body)
					if e != nil {
						return
					}
					req, e := http.NewRequestWithContext(context.Background(), "POST", f.Endpoint+"/", bytes.NewReader(raw))
					if e != nil {
						t.Error(e)
						return
					}
					req.Header = r.Header.Clone()
					res, e := http.DefaultClient.Do(req)
					if e != nil {
						t.Error(e)
						return
					}
					defer res.Body.Close()
					body, e := io.ReadAll(res.Body)
					if e != nil {
						t.Error(e)
						return
					}
					target := r.Header.Get("X-Amz-Target")
					mutation := target == "DynamoDB_20120810.ExecuteStatement" || target == "DynamoDB_20120810.PutItem" || target == "DynamoDB_20120810.TransactWriteItems"
					if mutation {
						if res.StatusCode != 200 {
							t.Errorf("native mutation rejected before fault: %d %s", res.StatusCode, body)
						}
						writes.Add(1)
						mu.Lock()
						nativeReply = bytes.Clone(body)
						mu.Unlock()
						close(arrived)
						if mode != "loss" {
							<-release
						}
						conn, _, e := w.(http.Hijacker).Hijack()
						if e == nil {
							conn.Close()
						}
						return
					}
					w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
					w.WriteHeader(res.StatusCode)
					_, _ = w.Write(body)
				}))
				defer proxy.Close()
				defer unblock()
				cfg := config(f)
				cfg.Endpoint = proxy.URL
				c, e := Open(t.Context(), cfg, f.Secret, f.Token)
				if e != nil {
					t.Fatal(e)
				}
				defer c.Close()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				type result struct {
					out ExecutionResult
					err error
				}
				done := make(chan result, 1)
				go func() { r, e := c.ExecuteStatement(ctx, source, 10); done <- result{r, e} }()
				select {
				case <-arrived:
				case <-time.After(15 * time.Second):
					t.Fatal("original native mutation did not return")
				}
				if mode == "cancel" {
					cancel()
				}
				if mode == "close" {
					c.Close()
				}
				unblock()
				var resultValue result
				select {
				case resultValue = <-done:
				case <-time.After(10 * time.Second):
					t.Fatal("executor did not acknowledge cancellation")
				}
				if resultValue.err == nil || len(resultValue.out.Receipts) == 0 || c.Alive() {
					t.Fatal("uncertain write did not retire executor", resultValue.err)
				}
				original := resultValue.out.Receipts[len(resultValue.out.Receipts)-1].Clone()
				if !original.Submitted || !original.WriteOutcomeUnknown || original.ResponseComplete {
					t.Fatal("original unknown receipt lost")
				}
				_, e = c.ExecuteStatement(t.Context(), source, 10)
				if !errors.Is(e, ErrRetired) || writes.Load() != 1 {
					t.Fatal("write replayed", e)
				}
				old := nativeDo(t, direct, "GetItem", map[string]any{"TableName": f.Table, "Key": key, "ConsistentRead": true})
				current := nativeDo(t, direct, "GetItem", map[string]any{"TableName": f.Table, "Key": destination, "ConsistentRead": true})
				if family == "partiql_delete" {
					if len(object(current.Body)["Item"]) != 0 {
						t.Fatal("native delete did not apply")
					}
				} else if !bytes.Contains(current.Body, []byte(`after`)) {
					t.Fatal("native write effect missing")
				}
				if family == "dbx_move" && len(object(old.Body)["Item"]) != 0 {
					t.Fatal("native migration retained source")
				}
				mu.Lock()
				native := bytes.Clone(nativeReply)
				mu.Unlock()
				saveEvidence(t, f, "native-execution178-fault-"+family+"-"+mode, map[string]any{"family": family, "mode": mode, "source": source, "original": original, "native_reply": json.RawMessage(native), "source_key": key, "destination_key": destination, "source_read": old, "destination_read": current, "writes": writes.Load(), "no_replay": true, "native_effect_verified": true})
			})
		}
	}
}

func TestDynamoDBNativeExecutionPaginationFaults(t *testing.T) {
	f := executionFixture(t)
	seed, err := Open(t.Context(), config(f), f.Secret, f.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer seed.Close()
	for n := 1; n <= 4; n++ {
		nativeDo(t, seed, "PutItem", map[string]any{"TableName": f.Table, "Item": key177("pagination178", strconv.Itoa(n))})
	}

	for _, mode := range []string{"repeat", "missing_token", "invalid_item"} {
		t.Run(mode, func(t *testing.T) {
			var mu sync.Mutex
			var replies []json.RawMessage
			var token json.RawMessage
			var reads atomic.Int32
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, e := io.ReadAll(r.Body)
				if e != nil {
					return
				}
				req, e := http.NewRequestWithContext(r.Context(), "POST", f.Endpoint+"/", bytes.NewReader(raw))
				if e != nil {
					t.Error(e)
					return
				}
				req.Header = r.Header.Clone()
				res, e := http.DefaultClient.Do(req)
				if e != nil {
					t.Error(e)
					return
				}
				defer res.Body.Close()
				body, e := io.ReadAll(res.Body)
				if e != nil {
					t.Error(e)
					return
				}
				if r.Header.Get("X-Amz-Target") == "DynamoDB_20120810.ExecuteStatement" {
					n := reads.Add(1)
					mu.Lock()
					replies = append(replies, bytes.Clone(body))
					v := object(body)
					switch mode {
					case "repeat":
						if n == 1 {
							token = bytes.Clone(v["NextToken"])
						} else {
							v["NextToken"] = bytes.Clone(token)
						}
					case "missing_token":
						delete(v, "NextToken")
						v["LastEvaluatedKey"] = json.RawMessage(`{"pk":{"S":"pagination178"},"sk":{"N":"1"}}`)
					case "invalid_item":
						v["Items"] = json.RawMessage(`[{"bad":{"N":"NaN"}}]`)
					}
					mu.Unlock()
					body, _ = json.Marshal(v)
				}
				w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
				w.WriteHeader(res.StatusCode)
				_, _ = w.Write(body)
			}))
			defer proxy.Close()
			cfg := config(f)
			cfg.Endpoint = proxy.URL
			c, e := Open(t.Context(), cfg, f.Secret, f.Token)
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			request := nativeRequest(t, "ExecuteStatement", map[string]any{"Statement": `SELECT * FROM "` + f.Table + `" WHERE "pk"=?`, "Parameters": []any{map[string]string{"S": "pagination178"}}, "Limit": 1})
			result, e := c.ExecutePartiQL(t.Context(), request, 10)
			if mode == "missing_token" {
				if e != nil || !result.Incomplete || len(result.Documents) != 1 {
					t.Fatal("partial native result falsely complete", e)
				}
			} else if !errors.Is(e, ErrProtocol) || result.Documents != nil {
				t.Fatal("invalid pagination published", e)
			}
			if reads.Load() > 2 {
				t.Fatal("native pagination loop not bounded")
			}
			mu.Lock()
			native := append([]json.RawMessage(nil), replies...)
			mu.Unlock()
			saveEvidence(t, f, "native-execution178-pagination-"+mode, map[string]any{"native_replies": native, "result": result, "queries": reads.Load(), "fault_after_native_response": true})
		})
	}
}
