package driverstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/jdbcplugin"
)

func TestManagedDremioPlugin(t *testing.T) {
	if os.Getenv("NYADB_DREMIO_IT") != "1" {
		t.Skip("requires isolated Dremio OSS with Flight and legacy endpoints")
	}
	fixture := os.Getenv("NYADB_DREMIO_FIXTURE")
	pw, err := os.ReadFile(filepath.Join(fixture, "password"))
	if err != nil || len(bytes.TrimSpace(pw)) == 0 {
		t.Fatal("missing fixture password")
	}
	pw = bytes.TrimSpace(pw)
	product := Product{Key: "dremio", Runtime: "java", MainClass: "app.dbx.jdbc.DbxJdbcPlugin"}
	for _, tc := range []struct{ mode, class, endpoint string }{
		{"arrow-flight-sql", "org.apache.arrow.driver.jdbc.ArrowFlightJdbcDriver", "jdbc:arrow-flight-sql://127.0.0.1:32010/?useEncryption=false"},
		{"legacy", "com.dremio.jdbc.Driver", "jdbc:dremio:direct=127.0.0.1:31010"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			dir := t.TempDir()
			store, err := New(dir)
			if err != nil {
				t.Fatal(err)
			}
			pin, err := store.Import(ctx, product, filepath.Join(fixture, tc.mode+".zip"))
			if err != nil || pin.JDBCClass != tc.class || !pin.Supports("dremio") {
				t.Fatal("driver import", err)
			}
			store, err = New(dir)
			if err != nil {
				t.Fatal(err)
			}
			list, err := store.List(ctx, product)
			if err != nil || len(list) != 1 || list[0].SHA256 != pin.SHA256 || list[0].JDBCClass != tc.class {
				t.Fatal("lost driver identity")
			}
			open := func(secret string) (*JDBCPluginRuntime, error) {
				lease, err := store.Acquire(ctx, pin.Key, pin.Version, pin.SHA256)
				if err != nil {
					t.Fatal("cannot acquire original package", err)
				}
				r, receipt, err := lease.StartJDBCPlugin(ctx, "dremio", map[string]any{"connection_string": tc.endpoint, "username": "nyaworkbench", "password": secret, "connect_timeout_secs": 30}, jdbcplugin.Options{}, nil)
				if err != nil {
					lease.Close()
				} else if !receipt.Connect.ExecutorAcknowledged || receipt.Connect.RemoteFailure {
					r.Close()
					t.Fatal("missing login acknowledgement")
				}
				if strings.Contains(fmt.Sprint(err), secret) {
					t.Fatal("secret in error")
				}
				return r, err
			}
			if r, err := open("invalid-fixture-password"); err == nil {
				r.Close()
				t.Fatal("incorrect password accepted")
			}
			r, err := open(string(pw))
			if err != nil {
				t.Fatal("login", err)
			}
			defer r.Close()
			if !errors.Is(store.Remove(ctx, pin.Key, pin.Version), ErrBusy) {
				t.Fatal("active driver is removable")
			}
			check := func(q string, want string) {
				t.Helper()
				receipt, err := r.Client.Execute(ctx, jdbcplugin.Query{SQL: q, MaxRows: 10, TimeoutSeconds: 30})
				var result struct{ Rows [][]json.RawMessage }
				if err != nil || !receipt.ExecutorAcknowledged || json.Unmarshal(receipt.Result, &result) != nil || len(result.Rows) != 1 || len(result.Rows[0]) == 0 || !bytes.Contains(result.Rows[0][0], []byte(want)) || bytes.Contains(receipt.OriginalResponse(), pw) {
					t.Fatal("query", q, err)
				}
			}
			check("SELECT version FROM sys.version", "26.0.5")
			check("SELECT SESSION_USER", "nyaworkbench")
			check(`USE "$scratch"`, "true")
			check("SELECT CURRENT_SCHEMA", "$scratch")
			receipt, err := r.Client.Call(ctx, "listSchemas", map[string]any{"database": ""})
			if err != nil || !bytes.Contains(receipt.Result, []byte(`"$scratch"`)) {
				t.Fatal("schemas", err)
			}
			if err = r.Close(); err != nil {
				t.Fatal(err)
			}
			if err = store.Remove(ctx, pin.Key, pin.Version); err != nil {
				t.Fatal("release", err)
			}
		})
	}
}
