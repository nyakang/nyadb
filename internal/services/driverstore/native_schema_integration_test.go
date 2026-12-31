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

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

func TestManagedXuguNative(t *testing.T) {
	verifyNativeSchemaPackage(t, "xugu", 5138)
}

func TestManagedVastbaseNative(t *testing.T) {
	verifyNativeSchemaPackage(t, "vastbase", 5432)
}

func verifyNativeSchemaPackage(t *testing.T, key string, port int) {
	prefix := "NYADB_" + strings.ToUpper(key)
	if os.Getenv(prefix+"_IT") != "1" {
		t.Skip("requires isolated " + key + " and its native DBX agent")
	}
	dir := os.Getenv(prefix + "_FIXTURE")
	raw, err := os.ReadFile(filepath.Join(dir, "login.json"))
	var login struct{ Database, Username, Password string }
	if err != nil || json.Unmarshal(raw, &login) != nil || login.Database == "" || login.Username == "" || login.Password == "" {
		t.Fatal("missing fixture login")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	root := t.TempDir()
	store, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	product := Product{Key: key, Runtime: "native"}
	pin, err := store.Import(ctx, product, filepath.Join(dir, key+".zip"))
	if err != nil || !pin.Supports(product.Key) {
		t.Fatal("import", err)
	}
	store, err = New(root)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := store.Acquire(ctx, pin.Key, pin.Version, pin.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	r, err := lease.Start(ctx, pin.Key, agentbridge.Options{})
	if err != nil {
		t.Fatal("start", err)
	}
	defer r.Close()
	if !errors.Is(store.Remove(ctx, pin.Key, pin.Version), ErrBusy) {
		t.Fatal("live package removed")
	}
	s, _, err := r.Client.OpenSession(ctx, map[string]any{"host": "127.0.0.1", "port": port, "database": login.Database, "username": login.Username, "password": login.Password})
	if err != nil {
		t.Fatal("open", err)
	}
	defer s.Close()
	schema := fmt.Sprintf("NYA%d", time.Now().UnixNano())
	name := "ITEMS"
	if key == "vastbase" {
		schema, name = strings.ToLower(schema), "items"
		receipt, e := s.Call(ctx, "connection_info", map[string]string{})
		var info struct{ Database, CompatibilityModeRaw string }
		if e != nil || !receipt.ExecutorAcknowledged || json.Unmarshal(receipt.Result, &info) != nil || info.Database != login.Database || info.CompatibilityModeRaw != "PG" {
			t.Fatal("Vastbase PG fixture identity", e)
		}
	}
	run := func(sql string) contract.SQLResult {
		t.Helper()
		receipt, e := s.Call(ctx, "execute_query", map[string]any{"sql": sql, "maxRows": 10, "timeoutSecs": 20})
		if e != nil {
			t.Fatal("statement", sql, e)
		}
		data, e := agentbridge.DecodeQuery(receipt, nil)
		if e != nil {
			t.Fatal("decode", sql, e)
		}
		return data.SQL
	}
	func() {
		run("CREATE SCHEMA " + schema)
		defer run("DROP SCHEMA " + schema)
		table := schema + "." + name
		run("CREATE TABLE " + table + " (ID INTEGER PRIMARY KEY,LABEL VARCHAR(120))")
		defer run("DROP TABLE " + table)
		run("INSERT INTO " + table + " VALUES(1,'你好')")
		run("INSERT INTO " + table + " VALUES(2,NULL)")
		for method, want := range map[string]string{"list_databases": login.Database, "list_schemas": schema, "list_objects": `"name":"` + name + `"`, "get_columns": `"is_primary_key":true`, "list_indexes": `"is_unique":true`, "get_table_ddl": "CREATE TABLE"} {
			receipt, e := s.Call(ctx, method, map[string]string{"schema": schema, "table": name})
			if e != nil || !receipt.ExecutorAcknowledged || !strings.Contains(string(receipt.Result), want) {
				t.Fatal(method, e)
			}
		}
		got := run("SELECT ID,LABEL FROM " + table + " ORDER BY ID")
		if len(got.Sets) != 1 || len(got.Sets[0].Rows) != 2 || got.Sets[0].Rows[0][1].Text != "你好" || got.Sets[0].Rows[1][1].Kind != contract.Null {
			t.Fatal("row projection")
		}
		if _, e := s.Call(ctx, "execute_query", map[string]string{"sql": "SELECT * FROM " + schema + ".MISSING"}); e == nil {
			t.Fatal("expected query failure")
		}
		if got := run("DELETE FROM " + table + " WHERE ID=1"); got.AffectedRows != 1 {
			t.Fatal("delete after error")
		}
	}()
	if _, err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if err = r.Close(); err != nil {
		t.Fatal(err)
	}
	if err = store.RemovePinned(ctx, pin.Key, pin.Version, pin.SHA256); err != nil {
		t.Fatal("uninstall", err)
	}
}
