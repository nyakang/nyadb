package driverstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

func TestManagedKylinAgent(t *testing.T) {
	if os.Getenv("NYADB_KYLIN_IT") != "1" {
		t.Skip("requires isolated Apache Kylin with its sample project")
	}
	fixture := os.Getenv("NYADB_KYLIN_FIXTURE")
	read := func(file string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(fixture, file))
		if err != nil || len(data) == 0 {
			t.Fatal("missing fixture", file)
		}
		return strings.TrimSpace(string(data))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	product := Product{Key: "kylin", Runtime: "java", MainClass: "com.dbx.agent.kylin.KylinAgent"}
	pin, err := store.Import(ctx, product, filepath.Join(fixture, "kylin.zip"))
	if err != nil || !pin.Supports(product.Key) || pin.Version != "5.0.5" || pin.SHA256 != read("kylin.digest") {
		t.Fatal("import", err)
	}
	store, err = New(dir)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := store.Acquire(ctx, pin.Key, pin.Version, pin.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	runtime, err := lease.Start(ctx, product.Key, agentbridge.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	if !errors.Is(store.Remove(ctx, pin.Key, pin.Version), ErrBusy) {
		t.Fatal("running driver removable")
	}
	s, _, err := runtime.Client.OpenSession(ctx, map[string]any{"host": "127.0.0.1", "port": 7070, "username": "ADMIN", "password": read("password"), "database": "learn_kylin"})
	if err != nil {
		t.Fatal("open", err)
	}
	defer s.Close()
	for method, want := range map[string]string{"list_databases": `"name":"defaultCatalog"`, "list_tables": `"name":"CUSTOMER"`, "get_columns": `"name":"C_CUSTKEY"`} {
		r, err := s.Call(ctx, method, map[string]string{"schema": "SSB", "table": "CUSTOMER"})
		if err != nil || !r.ExecutorAcknowledged || !strings.Contains(string(r.Result), want) {
			t.Fatal("metadata", method, err)
		}
	}
	r, err := s.Call(ctx, "execute_query", map[string]any{"sql": "SELECT 1", "maxRows": 1, "timeoutSecs": 60})
	if err != nil {
		t.Fatal("query", err)
	}
	result, err := agentbridge.DecodeQuery(r, nil)
	if err != nil || len(result.SQL.Sets) != 1 || len(result.SQL.Sets[0].Rows) != 1 || len(result.SQL.Sets[0].Columns) != 1 || result.SQL.Sets[0].Rows[0][0].Text != "1" {
		t.Fatal("scalar", err)
	}
	if _, err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if err = runtime.Close(); err != nil {
		t.Fatal(err)
	}
	if err = store.RemovePinned(ctx, pin.Key, pin.Version, pin.SHA256); err != nil {
		t.Fatal("remove", err)
	}
}
