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
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// The gateway holds a response already obtained from the native TLS endpoint.
// It never fabricates database rows or acknowledgements.
func TestMilvusDataNativeCancellation(t *testing.T) {
	f := deployment(t)
	if os.Getenv("NYADB_MILVUS_DATA_IT") != "1" {
		t.Skip("data fixture required")
	}
	target := f.Targets[0]
	cfg := f.config(target.Mode, target.Endpoint)
	admin := deploymentReady(t, cfg, f.Password)
	nativeCall(t, admin, "databases/create", map[string]any{"dbName": "fault166"})
	createCollection(t, admin, "fault166", "rows166")
	nativeCall(t, admin, "entities/insert", map[string]any{"dbName": "fault166", "collectionName": "rows166", "data": []any{map[string]any{"id": 166, "vector": []int{1, 0}, "title": "original native row"}}})
	ca, e := os.ReadFile(f.CA)
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		t.Fatal("gateway CA")
	}
	for _, mode := range []string{"cancel", "document-close", "session-close"} {
		t.Run(mode, func(t *testing.T) {
			tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "milvus.fixture", MinVersion: tls.VersionTLS12}}
			defer tr.CloseIdleConnections()
			client := &http.Client{Transport: tr, Timeout: 15 * time.Second}
			observed := make(chan []byte, 1)
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				input, e := io.ReadAll(io.LimitReader(r.Body, 1<<20))
				if e != nil {
					http.Error(w, "read request", 502)
					return
				}
				req, e := http.NewRequestWithContext(r.Context(), r.Method, target.Endpoint+r.URL.RequestURI(), bytes.NewReader(input))
				if e != nil {
					http.Error(w, "request", 502)
					return
				}
				req.Header.Set("Authorization", r.Header.Get("Authorization"))
				req.Header.Set("Content-Type", "application/json")
				response, e := client.Do(req)
				if e != nil {
					http.Error(w, "native upstream", 502)
					return
				}
				defer response.Body.Close()
				raw, e := io.ReadAll(io.LimitReader(response.Body, 1<<20))
				if e != nil {
					http.Error(w, "native response", 502)
					return
				}
				if strings.HasSuffix(r.URL.Path, "entities/query") && !bytes.Contains(input, []byte("count(*)")) {
					observed <- bytes.Clone(raw)
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(response.StatusCode)
				_, _ = w.Write(raw)
			}))
			defer server.Close()
			defer close(release)
			config := cfg
			config.Endpoint = server.URL
			config.TLSMode = "disable"
			config.CAFile = ""
			config.ServerName = ""
			s := scopedSession(t, 166, config, f.Password)
			object := s.Namespace("fault166").Object("table", "rows166")
			document, e := s.ReserveDataDocument(object)
			if e != nil {
				t.Fatal(e)
			}
			defer document.Close()
			runtime := document.Runtime()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			result := make(chan error, 1)
			go func() {
				_, e := runtime.AdvancedLoader(ctx, 166, "fault166", "rows166", contract.DataOptions{Object: object, Limit: 10})
				result <- e
			}()
			var raw []byte
			select {
			case raw = <-observed:
			case <-time.After(20 * time.Second):
				t.Fatal("native original response not observed")
			}
			body, e := envelope(raw)
			if e != nil {
				t.Fatal("gateway did not capture native success", e)
			}
			var rows []map[string]any
			if decode(body["data"], &rows) != nil || len(rows) != 1 || rows[0]["id"] != json.Number("166") {
				t.Fatal("gateway did not retain native row")
			}
			count, e := runtime.CountObservation(context.Background(), 166, "fault166", "rows166")
			if e != nil || count.Value != 1 {
				t.Fatal("count scope blocked by page", e)
			}
			closed := make(chan error, 1)
			switch mode {
			case "cancel":
				cancel()
				closed <- nil
			case "document-close":
				go func() { closed <- document.Close() }()
			case "session-close":
				go func() { closed <- s.Close() }()
			}
			select {
			case e = <-result:
				if e == nil {
					t.Fatal("cancelled native read published")
				}
			case <-time.After(10 * time.Second):
				t.Fatal("original executor did not acknowledge cancellation")
			}
			select {
			case closeErr := <-closed:
				if closeErr != nil {
					t.Fatal(closeErr)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("close did not wait/finish")
			}
			_, nextErr := runtime.AdvancedLoader(context.Background(), 166, "fault166", "rows166", contract.DataOptions{Object: object, Limit: 10})
			if mode == "cancel" && !errors.Is(nextErr, ErrRetired) || mode != "cancel" && !errors.Is(nextErr, contract.ErrRevoked) {
				t.Fatal("old read reused", nextErr)
			}
			var failure *contract.DataReadError
			if !errors.As(e, &failure) || failure.Object != object || failure.NativeJSON == "" {
				t.Fatal("cancelled original read receipt lost")
			}
			deploymentEvidence(t, f, "data166-"+mode, map[string]any{"native_response": json.RawMessage(raw), "original_failed_read": json.RawMessage(failure.NativeJSON), "executor_error": e.Error(), "count_independent": true, "original_read_retired": true})
		})
	}
}
