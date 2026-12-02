package milvus

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMilvusDataWriteIndependentReadback(t *testing.T) {
	f := deployment(t)
	if os.Getenv("NYADB_MILVUS_WRITE_IT") != "1" {
		t.Skip("owned native write fixture required")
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
	fixtures := []struct {
		label, database, collection, title string
		count                              int
	}{
		{"entities", "write168", "entities", "concurrent", 1}, {"typed-int64", "write168", "typed_int64", "after", 1}, {"typed-varchar", "write168", "typed_varchar", "after", 1},
		{"loss", "fault168", "fault_loss", "after", 1}, {"partial", "fault168", "fault_partial", "after", 1}, {"cancel", "fault168", "fault_cancel", "after", 1}, {"document-close", "fault168", "fault_document_close", "after", 1}, {"session-close", "fault168", "fault_session_close", "after", 1}, {"prefix", "fault168", "fault_prefix", "after", 2}, {"ui", "writeui168", "entities", "unknown", 1}, {"business", "fault168", "", "", 0},
		{"scalars", "write168", "scalars", "preserve JSON", 1},
	}
	for _, fixture := range fixtures {
		operation := "entities/query"
		body := map[string]any{"dbName": fixture.database, "collectionName": fixture.collection, "filter": "", "outputFields": []string{"*"}, "limit": 10, "consistencyLevel": "Strong"}
		if fixture.label == "business" {
			operation = "collections/list"
			body = map[string]any{"dbName": fixture.database}
		}
		input, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		request, e := http.NewRequestWithContext(t.Context(), "POST", f.Targets[0].Endpoint+"/v2/vectordb/"+operation, bytes.NewReader(input))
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
			t.Fatal("native readback", e)
		}
		var envelope struct {
			Code json.Number
			Data json.RawMessage
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if decoder.Decode(&envelope) != nil || envelope.Code != "0" && envelope.Code != "200" {
			t.Fatal("native code")
		}
		if fixture.label == "business" {
			var names []string
			if json.Unmarshal(envelope.Data, &names) != nil || slices.Contains(names, "fault_business") || len(names) != 6 {
				t.Fatal("native business failure fixture state")
			}
		} else {
			var rows []map[string]any
			decoder = json.NewDecoder(bytes.NewReader(envelope.Data))
			decoder.UseNumber()
			if decoder.Decode(&rows) != nil || len(rows) != fixture.count {
				t.Fatal("native rows", fixture.label)
			}
			for _, row := range rows {
				if row["title"] != fixture.title {
					t.Fatal("native final entity", fixture.label)
				}
			}
			if fixture.label == "typed-int64" && rows[0]["pk"] != json.Number("9007199254740993") {
				t.Fatal("exact native primary")
			}
			if fixture.label == "typed-varchar" && rows[0]["pk"] != `quote"猫\next` {
				t.Fatal("native string primary")
			}
			if fixture.label == "typed-int64" || fixture.label == "typed-varchar" {
				if rows[0]["optional"] != nil || rows[0]["defaulted"] != json.Number("7") {
					t.Fatal("native defaults")
				}
			}
			if fixture.label == "scalars" {
				for field, value := range map[string]any{"n8": json.Number("127"), "n16": json.Number("32767"), "n32": json.Number("2147483647"), "n64": json.Number("-9007199254740993"), "f32": json.Number("0.125"), "f64": json.Number("0.0625"), "flag": true} {
					if rows[0][field] != value {
						t.Fatal("independent native scalar", field)
					}
				}
				wire, ok := rows[0]["payload"].(string)
				if !ok {
					t.Fatal("declared JSON native text")
				}
				var payload map[string]any
				decoder = json.NewDecoder(strings.NewReader(wire))
				decoder.UseNumber()
				if decoder.Decode(&payload) != nil {
					t.Fatal("native JSON text")
				}

				if payload["big"] != json.Number("9007199254740993") {
					t.Fatal("independent JSON precision")
				}
				nested, ok := payload["nested"].([]any)
				if !ok || len(nested) != 4 || nested[0] != json.Number("1") || nested[1] != "猫" || nested[2] != true || nested[3] != nil {
					t.Fatal("independent native JSON members")
				}
			}
			if fixture.label == "ui" {
				if rows[0]["preserved"] != "keep" || rows[0]["id"] != json.Number("9007199254740993") {
					t.Fatal("complete UI upsert")
				}
				wire, ok := rows[0]["payload"].(string)
				if !ok {
					t.Fatal("UI declared JSON native text")
				}
				var payload map[string]any
				decoder = json.NewDecoder(strings.NewReader(wire))
				decoder.UseNumber()
				if decoder.Decode(&payload) != nil || payload["exact"] != json.Number("9007199254740993") || payload["kind"] != "object" {
					t.Fatal("independent UI declared JSON preservation")
				}
			}
		}
		deploymentEvidence(t, f, "write168-"+fixture.label+"-independent", map[string]any{"request": json.RawMessage(input), "raw": json.RawMessage(raw), "status": response.StatusCode, "verified_chains": len(response.TLS.VerifiedChains), "tls_version": response.TLS.Version})
	}
}
