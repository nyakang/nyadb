package hbase

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func nativeHBaseProfile(t *testing.T) connections.Profile {
	t.Helper()
	if os.Getenv("NYADB_HBASE_IT") != "1" {
		t.Skip("requires an explicitly owned HBase REST fixture")
	}
	path := os.Getenv("NYADB_HBASE_CONFIG")
	if path == "" {
		t.Fatal("missing private HBase configuration")
	}
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Host, Image, Version, Container string
		Port                            uint16
	}
	if json.Unmarshal(raw, &cfg) != nil || cfg.Host != "127.0.0.1" || cfg.Port == 0 || cfg.Container == "" {
		t.Fatal("fixture must identify a loopback HBase REST product")
	}
	t.Logf("official HBase version=%s image=%s original_container=%s", cfg.Version, cfg.Image, cfg.Container)
	p, err := connections.Defaults(connections.HBase)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port = 892, "native HBase", cfg.Host, cfg.Port
	return p
}

func hbaseHTTP(t *testing.T, p connections.Profile, method, path string, body any) (int, []byte, http.Header) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = strings.NewReader(string(raw))
	}
	req, err := http.NewRequest(method, "http://"+p.Host+":"+strconv.Itoa(int(p.Port))+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, resp.Header
}

func nativeHBaseTable() string { return "nyadb_it_" + strconv.FormatInt(time.Now().UnixNano(), 36) }

func hbaseGetenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func TestNativeHBaseRESTMetadataEditsAndLeaseRecovery(t *testing.T) {
	p := nativeHBaseProfile(t)
	table := nativeHBaseTable()
	schema := map[string]any{"name": table, "ColumnSchema": []map[string]string{{"name": "cf", "VERSIONS": "1"}}}
	status, _, _ := hbaseHTTP(t, p, http.MethodPut, "/default%3A"+table+"/schema", schema)
	if status < 200 || status >= 300 {
		t.Fatalf("create table status=%d", status)
	}
	t.Cleanup(func() { hbaseHTTP(t, p, http.MethodDelete, "/default%3A"+table+"/schema", nil) })
	row := func(key, value string) map[string]any {
		return map[string]any{"Row": []map[string]any{{"key": base64.StdEncoding.EncodeToString([]byte(key)), "Cell": []map[string]string{{"column": base64.StdEncoding.EncodeToString([]byte("cf:q")), "$": base64.StdEncoding.EncodeToString([]byte(value))}}}}}
	}
	status, _, _ = hbaseHTTP(t, p, http.MethodPut, "/default%3A"+table+"/cm93MQ==", row("row1", "one"))
	if status < 200 || status >= 300 {
		t.Fatalf("put row status=%d", status)
	}
	session, err := OpenSession(context.Background(), p, "")
	if err != nil {
		t.Fatal(err)
	}
	s := session.(*Session)
	t.Cleanup(func() { _ = s.Close() })
	namespaces, err := s.Namespaces(context.Background())
	if err != nil || len(namespaces) < 1 {
		t.Fatalf("namespaces=%+v err=%v", namespaces, err)
	}
	objects, err := s.Browse(context.Background(), contract.NamespaceRef{ProfileID: p.ID, Catalog: "default"})
	if err != nil || len(objects) != 1 || objects[0].Name != table {
		t.Fatalf("browse=%+v err=%v", objects, err)
	}
	object := objects[0].Ref
	metadata, err := s.TableMetadata(context.Background(), object)
	if err != nil || len(metadata.Columns) != 1 || metadata.Columns[0].Name != "cf" {
		t.Fatalf("metadata=%+v err=%v", metadata, err)
	}
	runtime := s.DataRuntime()
	page, err := runtime.AdvancedLoader(context.Background(), p.ID, "default", table, contract.DataOptions{Object: object, Limit: 10})
	if err != nil || len(page.Rows) != 1 || len(page.RowSnapshots) != 1 || page.Rows[0][0].Value.Text != "row1" || page.Rows[0][1].Value.Text != "one" {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	updated, err := runtime.Saver(context.Background(), p.ID, "default", table, []contract.DataEdit{{Kind: "update", Original: page.RowSnapshots[0], Values: map[string]contract.DataValue{"cf:q": {Kind: contract.Text, Text: "two"}}}})
	if err != nil || updated.Applied != 1 || !updated.CommitConfirmed || updated.Outcomes[0].Saved == nil {
		t.Fatalf("update=%+v err=%v", updated, err)
	}
	if _, err = runtime.Saver(context.Background(), p.ID, "default", table, []contract.DataEdit{{Kind: "update", Original: page.RowSnapshots[0], Values: map[string]contract.DataValue{"cf:q": {Kind: contract.Text, Text: "stale"}}}}); !errors.Is(err, contract.ErrDataConflict) {
		t.Fatalf("stale update err=%v", err)
	}
	inserted, err := runtime.Saver(context.Background(), p.ID, "default", table, []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"row_key": {Kind: contract.Text, Text: "row2"}, "cf:q": {Kind: contract.Text, Text: "three"}}}})
	if err != nil || inserted.Applied != 1 {
		t.Fatalf("insert=%+v err=%v", inserted, err)
	}
	refreshed, err := runtime.AdvancedLoader(context.Background(), p.ID, "default", table, contract.DataOptions{Object: object, Limit: 10})
	if err != nil || len(refreshed.Rows) != 2 {
		t.Fatalf("refreshed=%+v err=%v", refreshed, err)
	}
	deleted, err := runtime.Saver(context.Background(), p.ID, "default", table, []contract.DataEdit{{Kind: "delete", Original: refreshed.RowSnapshots[1]}})
	if err != nil || deleted.Applied != 1 {
		t.Fatalf("delete=%+v err=%v", deleted, err)
	}
	lease, err := runtime.ReserveDocument(object)
	if err != nil {
		t.Fatal(err)
	}
	bound := lease.Runtime()
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := bound.AdvancedLoader(context.Background(), p.ID, "default", table, contract.DataOptions{Object: object, Limit: 1}); !errors.Is(err, contract.ErrRevoked) {
		t.Fatalf("closed lease read err=%v", err)
	}
	readOnly := p
	readOnly.ID++
	readOnly.HBaseOptions.ReadOnly = true
	roSession, err := OpenSession(context.Background(), readOnly, "")
	if err != nil {
		t.Fatal(err)
	}
	roRuntime := roSession.(*Session).DataRuntime()
	if _, err := roRuntime.Saver(context.Background(), readOnly.ID, "default", table, []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"row_key": {Kind: contract.Text, Text: "blocked"}, "cf:q": {Kind: contract.Text, Text: "blocked"}}}}); !errors.Is(err, contract.ErrUnsupported) {
		t.Fatalf("read-only write err=%v", err)
	}
	_ = roSession.Close()
}

func TestNativeHBaseRESTTLSRoundTrip(t *testing.T) {
	if os.Getenv("NYADB_HBASE_TLS_IT") != "1" {
		t.Skip("set NYADB_HBASE_TLS_IT=1 with an owned HTTPS HBase REST endpoint")
	}
	p := nativeHBaseProfile(t)
	p.TLSMode = hbaseGetenv("NYADB_HBASE_TLS_MODE", "verify-full")
	p.HBaseOptions.CAFile = os.Getenv("NYADB_HBASE_TLS_CA")
	p.HBaseOptions.ClientCertFile = os.Getenv("NYADB_HBASE_TLS_CERT")
	p.HBaseOptions.ClientKeyFile = os.Getenv("NYADB_HBASE_TLS_KEY")
	p.HBaseOptions.ServerName = hbaseGetenv("NYADB_HBASE_TLS_SERVER_NAME", "localhost")
	p, err := connections.NormalizeProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	session, err := OpenSession(context.Background(), p, "")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	namespaces, err := session.(*Session).Namespaces(context.Background())
	if err != nil || len(namespaces) == 0 {
		t.Fatalf("TLS HBase namespaces=%+v err=%v", namespaces, err)
	}
	bad := p
	bad.HBaseOptions.ClientCertFile = ""
	bad.HBaseOptions.ClientKeyFile = ""
	if rejected, e := OpenSession(context.Background(), bad, ""); e == nil {
		rejected.Close()
		t.Fatal("HBase TLS proxy accepted a connection without the required client certificate")
	}
}
