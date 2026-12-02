package milvus

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// This parser and HTTP transport are independent of the adapter's vector
// conversions. Expected native byte strings are fixed known encodings.
func TestMilvusVectorTypesIndependentReadback(t *testing.T) {
	f := deployment(t)
	if os.Getenv("NYADB_MILVUS_TYPES_IT") != "1" {
		t.Skip("owned native type fixture required")
	}
	raw, e := os.ReadFile(f.CA)
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		t.Fatal("CA")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "milvus.fixture", MinVersion: tls.VersionTLS12}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
	cases := []struct {
		kind, query, wire, uiquery, uiwire string
		score, uiscore                     float64
	}{
		{"float16vector", "[-0.5,2,-1,0]", `"ALgAQAC8AAA="`, "[0,1]", `"AAAAPA=="`, 1, 1},
		{"bfloat16vector", "[-0.5,2,-1,0]", `"AL8AQIC/AAA="`, "[0,1]", `"AACAPw=="`, 1, 1},
		{"binaryvector", "[255,0]", `"/wA="`, "[128]", `"gA=="`, 0, 0},
		{"sparsefloatvector", `{"1":2,"17":3}`, `{"1":2,"17":3}`, `{"7":2}`, `{"7":2}`, 13, 4},
	}
	if f.Version == "2.6.6" {
		cases = append(cases, struct {
			kind, query, wire, uiquery, uiwire string
			score, uiscore                     float64
		}{"int8vector", "[127,0,-1,-128]", `"fwD/gA=="`, "[-128,127]", `"gH8="`, 1, 1})
	}
	for _, tc := range cases {
		evidence := map[string]any{}
		for _, stage := range []string{"query", "search", "ui-query", "ui-search"} {
			ui := strings.HasPrefix(stage, "ui-")
			operation := strings.TrimPrefix(stage, "ui-")
			db, collection, field, key, title, vector, wire, score := "types169", tc.kind, "embedding", "pk", "final", tc.query, tc.wire, tc.score
			if ui {
				db, collection, field, key, title, vector, wire, score = "typeui169_"+tc.kind, "entities", "vector", "id", "unknown", tc.uiquery, tc.uiwire, tc.uiscore
			}
			body := map[string]any{"dbName": db, "collectionName": collection, "outputFields": []string{"*"}, "limit": 10, "consistencyLevel": "Strong"}
			if operation == "query" {
				body["filter"] = ""
			} else {
				body["annsField"] = field
				body["data"] = []any{json.RawMessage(vector)}
			}
			input, e := json.Marshal(body)
			if e != nil {
				t.Fatal(e)
			}
			request, e := http.NewRequestWithContext(t.Context(), "POST", f.Targets[0].Endpoint+"/v2/vectordb/entities/"+operation, bytes.NewReader(input))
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
				t.Fatal("native readback", e)
			}
			var value struct {
				Code int
				Data []map[string]any
			}
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.UseNumber()
			if decoder.Decode(&value) != nil || value.Code != 0 || len(value.Data) != 1 {
				t.Fatal("native row", tc.kind, stage)
			}
			row := value.Data[0]
			if row[key] != json.Number("9007199254740993") || row["title"] != title {
				t.Fatal("original identity/title", tc.kind, stage)
			}
			var expected any
			decoder = json.NewDecoder(strings.NewReader(wire))
			decoder.UseNumber()
			if decoder.Decode(&expected) != nil || !reflect.DeepEqual(row[field], expected) {
				t.Fatal("independent vector bytes", tc.kind, stage, row[field], expected)
			}
			if operation == "search" {
				n, ok := row["distance"].(json.Number)
				number, e := n.Float64()
				if !ok || e != nil || math.Abs(number-score) > 0.000001 {
					t.Fatal("native search score", tc.kind, stage, row["distance"])
				}
			}
			text, ok := row["payload"].(string)
			if !ok {
				t.Fatal("native declared JSON")
			}
			var payload map[string]any
			decoder = json.NewDecoder(strings.NewReader(text))
			decoder.UseNumber()
			if decoder.Decode(&payload) != nil || payload["exact"] != json.Number("9007199254740993") {
				t.Fatal("preserved JSON precision")
			}
			if ui && (row["preserved"] != "keep" || payload["kind"] != "object") {
				t.Fatal("whole original UI entity")
			}
			evidence[stage] = map[string]any{"request": json.RawMessage(input), "raw": json.RawMessage(raw), "status": response.StatusCode, "verified_chains": len(response.TLS.VerifiedChains)}
		}
		deploymentEvidence(t, f, "types169-"+tc.kind+"-independent", evidence)
	}
}
