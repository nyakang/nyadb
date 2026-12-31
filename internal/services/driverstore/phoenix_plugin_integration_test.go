package driverstore

import (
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

func TestManagedPhoenixPlugin(t *testing.T) {
	if os.Getenv("NYADB_PHOENIX_IT") != "1" {
		t.Skip("requires isolated HBase 2.5 with Phoenix and Query Server")
	}
	fixture := os.Getenv("NYADB_PHOENIX_FIXTURE")
	product := Product{Key: "phoenix", Runtime: "java", MainClass: "app.dbx.jdbc.DbxJdbcPlugin"}
	for _, tc := range []struct{ mode, class, url string }{
		{"query-server", "org.apache.phoenix.queryserver.client.Driver", "jdbc:phoenix:thin:url=http://127.0.0.1:8765;serialization=PROTOBUF"},
		{"direct", "org.apache.phoenix.jdbc.PhoenixDriver", "jdbc:phoenix:127.0.0.1:2181:/hbase"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
			defer cancel()
			dir := t.TempDir()
			store, err := New(dir)
			if err != nil {
				t.Fatal(err)
			}
			pin, err := store.Import(ctx, product, filepath.Join(fixture, tc.mode+".zip"))
			if err != nil || pin.JDBCClass != tc.class || !pin.Supports("phoenix") {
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
			runtime, start, err := lease.StartJDBCPlugin(ctx, "phoenix", map[string]any{"connection_string": tc.url, "connect_timeout_secs": 90}, jdbcplugin.Options{}, nil)
			if err != nil {
				t.Fatal("connect", err)
			}
			defer runtime.Close()
			if !start.Connect.ExecutorAcknowledged || start.Connect.RemoteFailure || !errors.Is(store.Remove(ctx, pin.Key, pin.Version), ErrBusy) {
				t.Fatal("connection or driver lifetime")
			}
			name := fmt.Sprintf("NYA_%d", time.Now().UnixNano())
			target := "NYADB." + name
			run := func(schema, sql string) string {
				t.Helper()
				r, e := runtime.Client.Execute(ctx, jdbcplugin.Query{Schema: schema, SQL: sql, MaxRows: 10, TimeoutSeconds: 30})
				var data struct{ Rows json.RawMessage }
				if e != nil || !r.ExecutorAcknowledged || r.RemoteFailure || json.Unmarshal(r.Result, &data) != nil {
					t.Fatal("statement", sql, e, r.Diagnostic)
				}
				return string(data.Rows)
			}
			run("", "CREATE TABLE "+target+" (ID INTEGER NOT NULL PRIMARY KEY, LABEL VARCHAR)")
			func() {
				defer run("", "DROP TABLE "+target)
				run("", "UPSERT INTO "+target+" VALUES (1,'汉字')")
				run("", "UPSERT INTO "+target+" VALUES (2,NULL)")
				if got := run("NYADB", "SELECT * FROM "+name+" ORDER BY ID"); got != `[[1,"汉字"],[2,null]]` {
					t.Fatal("round trip", got)
				}
				r, e := runtime.Client.Call(ctx, "listSchemas", map[string]any{"database": ""})
				if e != nil || !strings.Contains(string(r.Result), `"NYADB"`) {
					t.Fatal("schemas", e)
				}
				r, e = runtime.Client.Call(ctx, "getColumns", map[string]any{"database": "", "schema": "NYADB", "table": name})
				var cols []struct{ Name string }
				if e != nil || json.Unmarshal(r.Result, &cols) != nil || len(cols) != 2 || cols[0].Name != "ID" || cols[1].Name != "LABEL" {
					t.Fatal("columns", e)
				}
				// Thin JDBC may omit is_primary_key. Verify against the original server catalog.
				if got := run("", "SELECT COLUMN_NAME, KEY_SEQ FROM SYSTEM.CATALOG WHERE TABLE_SCHEM='NYADB' AND TABLE_NAME='"+name+"' AND COLUMN_NAME IS NOT NULL ORDER BY ORDINAL_POSITION"); got != `[["ID",1],["LABEL",null]]` {
					t.Fatal("server keys", got)
				}
				run("", "DELETE FROM "+target+" WHERE ID=2")
				if got := run("", "SELECT COUNT(*) FROM "+target); got != "[[1]]" {
					t.Fatal("delete", got)
				}
			}()
			if err = runtime.Close(); err != nil {
				t.Fatal(err)
			}
			if err = store.RemovePinned(ctx, pin.Key, pin.Version, pin.SHA256); err != nil {
				t.Fatal("uninstall", err)
			}
		})
	}
}
