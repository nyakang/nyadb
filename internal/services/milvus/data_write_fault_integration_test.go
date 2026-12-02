package milvus

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// All acknowledgements are obtained from native Milvus. The gateway only
// withholds/truncates original bytes after the real database has responded.
func TestMilvusDataNativeWriteUncertainty(t *testing.T) {
	f := deployment(t)
	if os.Getenv("NYADB_MILVUS_WRITE_IT") != "1" {
		t.Skip("owned native write fixture required")
	}
	target := f.Targets[0]
	cfg := f.config(target.Mode, target.Endpoint)
	admin := deploymentReady(t, cfg, f.Password)
	nativeCall(t, admin, "databases/create", map[string]any{"dbName": "fault168"})
	pem, e := os.ReadFile(f.CA)
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		t.Fatal("native CA")
	}
	for _, mode := range []string{"loss", "partial", "cancel", "document_close", "session_close", "prefix", "business"} {
		t.Run(mode, func(t *testing.T) {
			name := "fault_" + mode
			createCollection(t, admin, "fault168", name)
			rows := []any{map[string]any{"id": 1, "vector": []int{1, 0}, "title": "before"}}
			if mode == "prefix" {
				rows = append(rows, map[string]any{"id": 2, "vector": []int{0, 1}, "title": "before"})
			}
			nativeCall(t, admin, "entities/insert", map[string]any{"dbName": "fault168", "collectionName": name, "data": rows})
			transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "milvus.fixture", MinVersion: tls.VersionTLS12}}
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
			observed := make(chan []byte, 1)
			release := make(chan struct{})
			var writes atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				input, e := io.ReadAll(io.LimitReader(r.Body, RequestLimit))
				if e != nil {
					http.Error(w, "input", 502)
					return
				}
				req, e := http.NewRequestWithContext(r.Context(), r.Method, target.Endpoint+r.URL.RequestURI(), bytes.NewReader(input))
				if e != nil {
					http.Error(w, "request", 502)
					return
				}
				req.Header.Set("Authorization", r.Header.Get("Authorization"))
				req.Header.Set("Content-Type", "application/json")
				if mode == "business" && strings.HasSuffix(r.URL.Path, "entities/upsert") {
					_, dropErr := admin.native(r.Context(), "collections/drop", map[string]any{"dbName": "fault168", "collectionName": name})
					if dropErr != nil {
						http.Error(w, "native fixture drop", 502)
						return
					}
				}
				response, e := client.Do(req)
				if e != nil {
					http.Error(w, "upstream", 502)
					return
				}
				defer response.Body.Close()
				raw, e := io.ReadAll(io.LimitReader(response.Body, ResponseLimit))
				if e != nil {
					http.Error(w, "native response", 502)
					return
				}
				if strings.HasSuffix(r.URL.Path, "entities/upsert") {
					attempt := writes.Add(1)
					if mode != "prefix" || attempt == 2 {
						observed <- bytes.Clone(raw)
						switch mode {
						case "loss", "prefix":
							connection, _, e := w.(http.Hijacker).Hijack()
							if e == nil {
								connection.Close()
							}
							return
						case "business":
							// Forward the complete native business failure unchanged.
						case "partial":
							w.Header().Set("Content-Type", "application/json")
							w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
							w.WriteHeader(response.StatusCode)
							w.Write(raw[:len(raw)/2])
							return
						default:
							select {
							case <-release:
							case <-r.Context().Done():
								return
							}
						}
					}
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(response.StatusCode)
				w.Write(raw)
			}))
			defer server.Close()
			defer close(release)
			config := cfg
			config.Endpoint = server.URL
			config.TLSMode = "disable"
			config.CAFile = ""
			config.ServerName = ""
			session := scopedSession(t, 168, config, f.Password)
			document, e := session.ReserveDataDocument(session.Namespace("fault168").Object("table", name))
			if e != nil {
				t.Fatal(e)
			}
			defer document.Close()
			l := document.(*dataLease)
			page, e := l.page(t.Context(), 168, "fault168", name, contract.DataOptions{Object: l.object, Limit: 10})
			if e != nil || len(page.RowSnapshots) != len(rows) {
				t.Fatal("original native rows", e)
			}
			var edits []contract.DataEdit
			for _, original := range page.RowSnapshots {
				edits = append(edits, contract.DataEdit{Kind: "update", Original: original, Values: map[string]contract.DataValue{"title": {Kind: contract.Text, Text: "after"}}})
			}
			plan, e := l.previewEdits(t.Context(), 168, "fault168", name, edits)
			if e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			type completion struct {
				Result *contract.DataEditResult
				Err    error
			}
			done := make(chan completion, 1)
			go func() { result, e := l.submitEdits(ctx, 168, "fault168", name, plan); done <- completion{result, e} }()
			var native []byte
			select {
			case native = <-observed:
			case <-time.After(20 * time.Second):
				t.Fatal("native write not observed")
			}
			body, e := envelope(native)
			if mode == "business" {
				var failure map[string]any
				if decode(native, &failure) != nil || failure["code"] == json.Number("0") {
					t.Fatal("missing native business error")
				}
			} else if e != nil || body["data"] == nil {
				t.Fatal("not actual native acknowledgement", e)
			}
			closed := make(chan error, 1)
			switch mode {
			case "cancel":
				cancel()
				closed <- nil
			case "document_close":
				go func() { closed <- document.Close() }()
			case "session_close":
				go func() { closed <- session.Close() }()
			default:
				closed <- nil
			}
			var result completion
			select {
			case result = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("original executor did not acknowledge")
			}
			select {
			case e = <-closed:
				if e != nil {
					t.Fatal(e)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("close did not release original executor")
			}
			if result.Err == nil || !errors.Is(result.Err, contract.ErrDataCommitUncertain) || result.Result == nil || !result.Result.Incomplete || !result.Result.CommitUncertain || result.Result.CommitConfirmed {
				t.Fatal("lost acknowledgement treated as complete", result.Err)
			}
			saved := result.Result.NativeJSON
			prefix := 0
			if mode == "prefix" {
				prefix = 1
			}
			if result.Result.Applied != prefix || len(result.Result.Outcomes) != prefix || result.Result.Sequential.Statements[prefix].State != contract.DataWriteUnknown {
				t.Fatal("original sequential progress")
			}
			var read Receipt
			if mode == "business" {
				list, r, e := admin.Collections(t.Context(), "fault168")
				read = r
				if e != nil {
					t.Fatal(e)
				}
				for _, n := range list {
					if n == name {
						t.Fatal("native fixture drop not applied")
					}
				}
			} else {
				read = nativeCall(t, admin, "entities/query", map[string]any{"dbName": "fault168", "collectionName": name, "filter": "", "limit": 10, "outputFields": []string{"*"}, "consistencyLevel": "Strong"})
				actual := nativeRows(t, read)
				if len(actual) != len(rows) {
					t.Fatal("native writes missing")
				}
				for _, row := range actual {
					if row["title"] != "after" {
						t.Fatal("native write was not applied")
					}
				}
			}

			if mode != "document_close" && mode != "session_close" && mode != "business" {
				page, e = l.page(t.Context(), 168, "fault168", name, contract.DataOptions{Object: l.object, Limit: 10})
				if e != nil {
					t.Fatal("independent later read", e)
				}
				next := []contract.DataEdit{{Kind: "update", Original: page.RowSnapshots[0], Values: map[string]contract.DataValue{"title": {Kind: contract.Text, Text: "replay"}}}}
				if _, e = l.previewEdits(t.Context(), 168, "fault168", name, next); !errors.Is(e, contract.ErrDataCommitUncertain) {
					t.Fatal("later read unblocked unknown write", e)
				}
			}
			if _, e = l.submitEdits(t.Context(), 168, "fault168", name, plan); e == nil {
				t.Fatal("unknown plan replayed")
			}
			if writes.Load() != int32(len(rows)) || result.Result.NativeJSON != saved {
				t.Fatal("receipt changed or replayed")
			}
			deploymentEvidence(t, f, "write168-"+mode, map[string]any{"result": result.Result, "native_original_response": json.RawMessage(native), "native_after": read, "applied_native_despite_unknown": mode != "business", "no_replay": true, "native_write_requests": writes.Load()})
		})
	}
}
