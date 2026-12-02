package milvus

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"time"
)

// Independent native readback uses neither the production client nor its
// parser/projector. It separates search scores from original entity values.
func TestMilvusVectorIndependentReadback(t *testing.T) {
	f := deployment(t)
	if os.Getenv("NYADB_MILVUS_VECTOR_IT") != "1" {
		t.Skip("owned native vector fixture required")
	}
	raw, e := os.ReadFile(f.CA)
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		t.Fatal("native readback CA")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "milvus.fixture", MinVersion: tls.VersionTLS12}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
	for _, fixture := range []struct{ label, database, collection, field, key, title, metric string }{
		{"cosine", "vector167", "metric_cosine", "vector", "id", "closest; 猫\nnext", "COSINE"},
		{"ip", "vector167", "metric_ip", "vector", "id", "closest; 猫\nnext", "IP"},
		{"l2", "vector167", "metric_l2", "vector", "id", "closest; 猫\nnext", "L2"},
		{"primary-pk", "keys167", "key_pk", "embedding", "pk", "original custom primary", "COSINE"},
		{"primary-distance", "keys167", "key_distance", "embedding", "distance", "original custom primary", "COSINE"},
		{"ui", "searchui167", "vectors", "vector", "id", "closest; 猫\nnext", "COSINE"},
	} {
		observations := map[string]any{}
		for _, operation := range []string{"query", "search"} {
			body := map[string]any{"dbName": fixture.database, "collectionName": fixture.collection, "limit": 3, "outputFields": []string{"*"}, "consistencyLevel": "Strong"}
			if operation == "query" {
				body["filter"] = fixture.key + " == 9007199254740993"
			} else {
				body["data"] = []any{[]int{1, 0}}
				body["annsField"] = fixture.field
			}
			input, e := json.Marshal(body)
			if e != nil {
				t.Fatal(e)
			}
			req, e := http.NewRequestWithContext(t.Context(), "POST", f.Targets[0].Endpoint+"/v2/vectordb/entities/"+operation, bytes.NewReader(input))
			if e != nil {
				t.Fatal(e)
			}
			req.Header.Set("Authorization", "Bearer root:"+f.Password)
			req.Header.Set("Content-Type", "application/json")
			response, e := client.Do(req)
			if e != nil {
				t.Fatal(e)
			}
			raw, e := io.ReadAll(io.LimitReader(response.Body, 1<<20))
			response.Body.Close()
			if e != nil || response.StatusCode != 200 {
				t.Fatal("native readback", e)
			}
			var value struct {
				Code json.Number
				Data []map[string]any
			}
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.UseNumber()
			if decoder.Decode(&value) != nil || value.Code != "0" && value.Code != "200" || len(value.Data) == 0 {
				t.Fatal("native response")
			}
			first := value.Data[0]
			if (operation == "query" || fixture.key != "distance") && first[fixture.key] != json.Number("9007199254740993") {
				t.Fatal("native exact primary key", fixture.label, operation)
			}
			if first["title"] != fixture.title {
				t.Fatal("native title", fixture.label, first["title"])
			}
			if fixture.database == "vector167" {
				if first["dynamic_big"] != json.Number("9007199254740992") {
					t.Fatal("native dynamic number observation changed")
				}
				if _, exists := first["dynamic_null"]; exists {
					t.Fatal("native dynamic null observation changed")
				}
			}

			distance := json.Number("12345")
			if operation == "search" {
				distance = "1"
				if fixture.metric == "L2" {
					distance = "0"
				}
			}
			if operation == "query" && fixture.key == "distance" {
				distance = "9007199254740993"
			}
			if (operation == "search" || fixture.key != "pk") && first["distance"] != distance {
				t.Fatal("original entity/search distance conflated", fixture.label, operation)
			}
			observations[operation] = map[string]any{"request": json.RawMessage(input), "raw": json.RawMessage(raw), "status": response.StatusCode, "verified_chains": len(response.TLS.VerifiedChains)}
		}
		deploymentEvidence(t, f, "vector167-"+fixture.label+"-independent", observations)
	}
}
