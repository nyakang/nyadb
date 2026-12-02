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
	"testing"
	"time"
)

// Use native HTTP/JSON independently of adapter field conversion and writes.
func TestMilvusSchemaIndependentReadback(t *testing.T) {
	f := schemaFixture(t)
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
	for _, tc := range []struct{ label, db, name string }{{"geometry-required", "geometry171", "required"}, {"geometry-nullable", "geometry171", "nullable"}, {"defaults", "defaults171", "rows"}, {"ui-geometry", "schemaui171_geometry", "entities"}, {"ui-defaults", "schemaui171_defaults", "entities"}} {
		input, _ := json.Marshal(map[string]any{"dbName": tc.db, "collectionName": tc.name, "filter": "", "outputFields": []string{"*"}, "limit": 20, "consistencyLevel": "Strong"})
		request, e := http.NewRequestWithContext(t.Context(), "POST", f.Targets[0].Endpoint+"/v2/vectordb/entities/query", bytes.NewReader(input))
		if e != nil {
			t.Fatal(e)
		}
		request.Header.Set("Authorization", "Bearer root:"+f.Password)
		request.Header.Set("Content-Type", "application/json")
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
		if f.Version == "2.5.10" && tc.label != "defaults" && tc.label != "ui-defaults" {
			if v["code"] != json.Number("65535") {
				t.Fatal("native Geometry version limitation", v["code"])
			}
		} else {
			if v["code"] != json.Number("0") {
				t.Fatal("native query", v["code"])
			}
			rows, ok := v["data"].([]any)
			if !ok {
				t.Fatal("rows")
			}
			switch tc.label {
			case "defaults":
				if len(rows) != 4 {
					t.Fatal("default row count")
				}
				for _, item := range rows {
					row := item.(map[string]any)
					id, ok := row["id"].(json.Number)
					if !ok {
						t.Fatal("native numeric id")
					}
					if id != "4" {
						if row["counter"] != json.Number("9007199254740992") || row["status"] != "new" {
							t.Fatal("observed native defaults")
						}
					} else {
						if row["counter"] != json.Number("-1") || row["status"] != "custom" {
							t.Fatal("original explicit defaults changed")
						}
					}
					if id == "1" {
						if row["note"] != nil || row["items"] != nil || row["payload"] != nil {
							t.Fatal("default NULL reset")
						}
					} else if row["note"] != "changed" {
						t.Fatal("native update")
					}
					if id == "2" && row["items"] != nil {
						t.Fatal("NULL Array changed")
					}
					if id == "3" && !reflect.DeepEqual(row["items"], map[string]any{"Data": nil}) {
						t.Fatal("empty Array changed")
					}
					if id == "4" {
						want := parse([]byte(`{"items":{"Data":{"LongData":{"data":[9007199254740993,-1]}}}}`))["items"]
						if !reflect.DeepEqual(row["items"], want) {
							t.Fatal("exact original Array")
						}
					}
					if id == "3" || id == "4" {
						text, ok := row["payload"].(string)
						if !ok || parse([]byte(text))["exact"] != json.Number("9007199254740993") {
							t.Fatal("exact original declared JSON")
						}
					}
				}
			case "ui-geometry", "ui-defaults":
				if len(rows) != 1 {
					t.Fatal("UI row count")
				}
				row := rows[0].(map[string]any)
				if row["id"] != json.Number("9007199254740993") || row["title"] != "unknown" || row["preserved"] != "keep" {
					t.Fatal("original unknown UI write missing")
				}
				if tc.label == "ui-geometry" {
					if row["shape"] != "LINESTRING (0 0, 1 1, 2 2)" {
						t.Fatal("native UI WKT")
					}
				} else {
					if row["status"] != "new" || row["counter"] != json.Number("9007199254740992") || row["note"] != nil || !reflect.DeepEqual(row["items"], map[string]any{"Data": nil}) {
						t.Fatal("native UI default reset/null/empty")
					}
				}
				text, ok := row["payload"].(string)
				if !ok || parse([]byte(text))["exact"] != json.Number("9007199254740993") {
					t.Fatal("UI exact declared JSON")
				}
			default:
				if len(rows) != 5 {
					t.Fatal("Geometry row count")
				}
				saved, e := os.ReadFile(filepath.Join(f.Evidence, "schema171-"+tc.label+".json"))
				if e != nil {
					t.Fatal(e)
				}
				edited := parse(saved)["edited_id"].(map[string]any)["Text"].(string)
				shapes := map[string]any{"1": "POINT (1 2)", "2": "LINESTRING (0 0, 1 1, 2 2)", "3": "POLYGON ((0 0, 0 2, 2 2, 2 0, 0 0))", "4": "MULTIPOINT (1 2, 3 4)", "5": "POINT (NaN NaN)"}
				shapes[edited] = "POINT (3 4)"
				if tc.name == "nullable" {
					shapes[edited] = nil
				}
				for _, item := range rows {
					row := item.(map[string]any)
					id, ok := row["id"].(json.Number)
					want, present := shapes[string(id)]
					if !ok || !present || row["shape"] != want || row["title"] != "preserved" || row["literal"] != "POINT (NaN NaN)" {
						t.Fatal("original Geometry missing after invalid WKT", row)
					}
				}
			}
		}
		deploymentEvidence(t, f, "schema171-"+tc.label+"-independent", map[string]any{"request": json.RawMessage(input), "raw": json.RawMessage(raw), "status": response.StatusCode, "verified_chains": len(response.TLS.VerifiedChains), "tls_version": response.TLS.Version})
	}
}
