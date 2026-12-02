package milvus

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Deliberately parse the native protobuf Array and acknowledgement JSON using
// only stdlib HTTP/JSON; adapter conversions are not an oracle for acceptance.
func TestMilvusGeneratedIndependentReadback(t *testing.T) {
	f := deployment(t)
	if os.Getenv("NYADB_MILVUS_GENERATED_IT") != "1" {
		t.Skip("owned native generated fixture required")
	}
	pem, e := os.ReadFile(f.CA)
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		t.Fatal("CA")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "milvus.fixture", MinVersion: tls.VersionTLS12}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
	parse := func(raw []byte) map[string]any {
		t.Helper()
		var v map[string]any
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		if d.Decode(&v) != nil {
			t.Fatal("JSON")
		}
		return v
	}
	cases := []struct{ name, wrapper, values string }{
		{"bool", "BoolData", "[false,true]"}, {"int8", "IntData", "[127,-128]"}, {"int16", "IntData", "[32767,-32768]"}, {"int32", "IntData", "[2147483647,-2147483648]"}, {"int64", "LongData", "[-9007199254740993,9007199254740993]"}, {"float", "FloatData", "[0.5,-0.125]"}, {"double", "DoubleData", "[0.5,-0.125]"}, {"varchar", "StringData", `["猫😀","last"]`}, {"bm25", "", ""}, {"autoidint64", "", ""}, {"autoidvarchar", "", ""},
	}
	for _, tc := range cases {
		evidence := map[string]any{}
		auto := strings.HasPrefix(tc.name, "autoid")
		stages := []string{"query", "ui-query"}
		if !auto {
			stages = append(stages, "search", "ui-search")
		}
		for _, stage := range stages {
			ui := strings.HasPrefix(stage, "ui-")
			op := strings.TrimPrefix(stage, "ui-")
			database, collection, key, title, vector := "generated170", tc.name, "pk", "final cat", "[1,0]"
			if ui {
				database, collection, key, title, vector = "genui170_"+tc.name, "entities", "id", "unknown", "[0,1]"
			}
			field := "embedding"
			if ui {
				field = "vector"
			}
			body := map[string]any{"dbName": database, "collectionName": collection, "outputFields": []string{"*"}, "limit": 10, "consistencyLevel": "Strong"}
			if op == "query" {
				body["filter"] = ""
			} else {
				body["annsField"] = field
				if tc.name == "bm25" {
					text := "cat"
					if ui {
						text = "unknown"
					}
					body["data"] = []string{text}
				} else {
					body["data"] = []any{json.RawMessage(vector)}
				}
			}
			input, _ := json.Marshal(body)
			request, e := http.NewRequestWithContext(t.Context(), "POST", f.Targets[0].Endpoint+"/v2/vectordb/entities/"+op, bytes.NewReader(input))
			if e != nil {
				t.Fatal(e)
			}
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", "Bearer root:"+f.Password)
			response, e := client.Do(request)
			if e != nil {
				t.Fatal(e)
			}
			raw, e := io.ReadAll(io.LimitReader(response.Body, 1<<20))
			response.Body.Close()
			if e != nil || response.StatusCode != 200 || len(response.TLS.VerifiedChains) == 0 {
				t.Fatal("TLS readback", e)
			}
			v := parse(raw)
			if v["code"] != json.Number("0") {
				t.Fatal("native error", tc.name, stage)
			}
			rows, ok := v["data"].([]any)
			if !ok || len(rows) != 1 {
				t.Fatal("native rows", tc.name, stage)
			}
			row := rows[0].(map[string]any)
			if row["title"] != title {
				t.Fatal("title", tc.name, stage)
			}
			if !auto {
				if row[key] != json.Number("9007199254740993") {
					t.Fatal("original key")
				}
			} else {
				label := "generated170-" + tc.name + ".json"
				if ui {
					label = "generated170-ui-" + tc.name + ".json"
				}
				saved, e := os.ReadFile(filepath.Join(f.Evidence, label))
				if e != nil {
					t.Fatal(e)
				}
				savedJSON := parse(saved)
				var expected any
				if ui {
					expected = savedJSON["native_original_ack"].(map[string]any)["data"].(map[string]any)["upsertIds"].([]any)[0]
				} else {
					expected = savedJSON["final_row"].(map[string]any)["Values"].(map[string]any)["pk"].(map[string]any)["Text"]
					if tc.name == "autoidint64" {
						expected = json.Number(expected.(string))
					}
				}
				if !reflect.DeepEqual(row[key], expected) {
					t.Fatal("typed generated acknowledgement differs from row", tc.name, stage)
				}
			}
			if tc.wrapper != "" {
				expected := parse([]byte(`{"items":` + tc.values + `}`))["items"]
				outer, ok := row["items"].(map[string]any)
				if !ok {
					t.Fatal("native array wrapper")
				}
				typed := outer["Data"].(map[string]any)[tc.wrapper].(map[string]any)["data"]
				if !reflect.DeepEqual(typed, expected) {
					t.Fatal("native array exact values", tc.name, stage)
				}
			}
			if tc.name == "bm25" {
				if _, ok := row[field]; ok {
					t.Fatal("unexpected raw generated vector")
				}
			}
			if op == "search" {
				n, ok := row["distance"].(json.Number)
				if !ok {
					t.Fatal("score")
				}
				score, e := n.Float64()
				if e != nil || score <= 0 {
					t.Fatal("score value")
				}
			}
			payload, ok := row["payload"].(string)
			if !ok || parse([]byte(payload))["exact"] != json.Number("9007199254740993") {
				t.Fatal("exact untouched JSON")
			}
			if ui && row["preserved"] != "keep" {
				t.Fatal("untouched field")
			}
			evidence[stage] = map[string]any{"request": json.RawMessage(input), "raw": json.RawMessage(raw), "status": response.StatusCode, "verified_chains": len(response.TLS.VerifiedChains)}
		}
		deploymentEvidence(t, f, "generated170-"+tc.name+"-independent", evidence)
	}
	for _, kind := range []string{"int64", "varchar"} {
		for _, mode := range []string{"loss", "partial", "cancel", "document_close", "session_close", "prefix", "business"} {
			label := "generated170-fault-" + kind + "-" + mode
			saved, e := os.ReadFile(filepath.Join(f.Evidence, label+".json"))
			if e != nil {
				t.Fatal(e)
			}
			original := parse(saved)
			operation := "entities/query"
			body := map[string]any{"dbName": "genfault170_" + kind, "collectionName": "fault_" + mode, "filter": "", "outputFields": []string{"*"}, "limit": 10, "consistencyLevel": "Strong"}
			if mode == "business" {
				operation = "collections/list"
				body = map[string]any{"dbName": "genfault170_" + kind}
			}
			input, _ := json.Marshal(body)
			request, e := http.NewRequestWithContext(t.Context(), "POST", f.Targets[0].Endpoint+"/v2/vectordb/"+operation, bytes.NewReader(input))
			if e != nil {
				t.Fatal(e)
			}
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", "Bearer root:"+f.Password)
			response, e := client.Do(request)
			if e != nil {
				t.Fatal(e)
			}
			raw, e := io.ReadAll(io.LimitReader(response.Body, 1<<20))
			response.Body.Close()
			if e != nil || response.StatusCode != 200 || len(response.TLS.VerifiedChains) == 0 {
				t.Fatal("TLS fault readback", e)
			}
			v := parse(raw)
			if v["code"] != json.Number("0") {
				t.Fatal("native fault readback")
			}
			rows, ok := v["data"].([]any)
			if !ok {
				t.Fatal("rows")
			}
			if mode == "business" {
				if len(rows) != 6 {
					t.Fatal("business collection count")
				}
				for _, n := range rows {
					if n == "fault_business" {
						t.Fatal("native drop not applied")
					}
				}
			} else {
				expected := 1
				if mode == "prefix" {
					expected = 2
				}
				if len(rows) != expected {
					t.Fatal("fault row count")
				}
				acknowledged := original["native_original_response"].(map[string]any)["data"].(map[string]any)["upsertIds"].([]any)[0]
				found := false
				for _, item := range rows {
					row := item.(map[string]any)
					if row["title"] != "after" {
						t.Fatal("native fault write missing")
					}
					id := row["id"]
					if reflect.DeepEqual(id, acknowledged) {
						found = true
					}
					text := ""
					if kind == "int64" {
						n, ok := id.(json.Number)
						if !ok {
							t.Fatal("numeric generated key")
						}
						text = string(n)
					} else {
						var ok bool
						text, ok = id.(string)
						if !ok {
							t.Fatal("string generated key")
						}
					}
					for _, old := range original["original_ids"].([]any) {
						oldText, ok := old.(map[string]any)["text"].(string)
						if !ok || oldText == "" {
							t.Fatal("original AutoID text missing or invalid")
						}
						if oldText == text {
							t.Fatal("old AutoID remained")
						}
					}
				}
				if !found {
					t.Fatal("unknown native acknowledged key missing")
				}
			}
			deploymentEvidence(t, f, label+"-independent", map[string]any{"request": json.RawMessage(input), "raw": json.RawMessage(raw), "status": response.StatusCode, "verified_chains": len(response.TLS.VerifiedChains)})
		}
	}

}
