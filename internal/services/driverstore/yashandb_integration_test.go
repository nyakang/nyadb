package driverstore

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

func TestManagedYashanDBAgent(t *testing.T) {
	if os.Getenv("NYADB_YASHANDB_IT") != "1" {
		t.Skip("requires isolated YashanDB 23 with a disposable schema")
	}
	fixture := os.Getenv("NYADB_YASHANDB_FIXTURE")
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
	product := Product{Key: "yashandb", Runtime: "java", MainClass: "com.dbx.agent.yashandb.YashandbAgent"}
	pin, err := store.Import(ctx, product, filepath.Join(fixture, "yashandb.zip"))
	if err != nil || !pin.Supports(product.Key) || pin.Version != "1.10.7" || pin.SHA256 != read("yashandb.digest") {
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
	runtime, err := lease.Start(ctx, product.Key, agentbridge.Options{ErrorCodes: agentbridge.YashanDBCodes})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	if !errors.Is(store.Remove(ctx, pin.Key, pin.Version), ErrBusy) {
		t.Fatal("running driver removable")
	}
	var login struct{ Username, Password, Database string }
	if json.Unmarshal([]byte(read("login.json")), &login) != nil || login.Username == "" || login.Password == "" || login.Database == "" {
		t.Fatal("fixture login")
	}
	s, _, err := runtime.Client.OpenSession(ctx, map[string]any{"host": "127.0.0.1", "port": 1688, "database": login.Database, "username": login.Username, "password": login.Password})
	if err != nil {
		t.Fatal("open", err)
	}
	defer s.Close()
	failure, err := s.Call(ctx, "execute_query", map[string]string{"sql": "SELECT * FROM NYADB.NYA_MISSING"})
	if err == nil || failure.RemoteError == nil || failure.RemoteError.NativeCode != "2012" || failure.RemoteError.SessionDisposition != "keep" || !failure.ExecutorAcknowledged {
		t.Fatal("missing table", err)
	}
	for method, want := range map[string]string{"list_databases": login.Database, "list_tables": `"name":"GRID_TEST"`, "get_columns": `"name":"ID"`} {
		r, err := s.Call(ctx, method, map[string]string{"schema": "NYADB", "table": "GRID_TEST"})
		if err != nil || !r.ExecutorAcknowledged || !strings.Contains(string(r.Result), want) {
			t.Fatal("metadata", method, err)
		}
	}
	r, err := s.Call(ctx, "execute_query", map[string]any{"sql": "SELECT ID FROM NYADB.GRID_TEST WHERE ID=1", "maxRows": 1, "timeoutSecs": 60})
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
