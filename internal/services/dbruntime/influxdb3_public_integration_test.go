package dbruntime

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInfluxDB3NativeBuiltinProfileNamespaceAndGeneration(t *testing.T) {
	if os.Getenv("NYADB_INFLUXDB3_IT") != "1" {
		t.Skip("requires owned native InfluxDB3")
	}
	for _, mode := range []string{"http", "anonymous", "tls", "prefix"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			endpoint := os.Getenv("NYADB_INFLUX3_" + strings.ToUpper(mode) + "_ENDPOINT")
			secret := os.Getenv("NYADB_INFLUX3_" + strings.ToUpper(mode) + "_TOKEN")
			options := url.Values{"database": {"original146"}, "auth": {"token"}, "sslmode": {"disable"}}
			if mode == "anonymous" {
				options.Set("auth", "none")
			}
			if mode == "tls" {
				options.Set("sslmode", "verify-full")
				options.Set("ca_file", os.Getenv("NYADB_INFLUX3_CA"))
				options.Set("server_name", "influx.native")
			}
			if mode == "prefix" {
				endpoint = os.Getenv("NYADB_INFLUX3_FAULT_ENDPOINT")
				secret = os.Getenv("NYADB_INFLUX3_HTTP_TOKEN")
				options.Set("trace", "runtime151")
			}
			u, err := url.Parse(endpoint)
			if err != nil || u.Host == "" {
				t.Fatal("incomplete native fixture")
			}
			u.Scheme = "influxdb3"
			u.RawQuery = options.Encode()
			if secret != "" {
				u.User = url.User(secret)
			}
			if mode == "prefix" {
				u.Path = "/owned/influx"
			}
			parsed, err := connections.ParseURI(u.String())
			if err != nil {
				t.Fatal("public URI", err)
			}
			p := parsed.Profile
			p.ID = 15101
			m := New()
			RegisterBuiltins(m, nil)
			defer m.Close()
			if err = m.Test(ctx, p, parsed.Password); err != nil || m.IsConnected(p.ID) {
				t.Fatal("probe failed or published", err)
			}
			if mode != "anonymous" {
				if err = m.Test(ctx, p, "wrong-original-token"); err == nil || m.IsConnected(p.ID) {
					t.Fatal("bad token accepted")
				}
			}
			session, err := m.ConnectSession(ctx, p, parsed.Password)
			if err != nil {
				t.Fatal(err)
			}
			n := contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "iox"}
			if m.Namespace(p.ID, "") != n {
				t.Fatal("default namespace changed")
			}
			q, err := contract.Require[contract.QueryProvider](session)
			if err != nil {
				t.Fatal(err)
			}
			lease, err := q.ReserveQuery(15101)
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Release()
			result, err := lease.Execute(ctx, "original146", "SELECT * FROM cpu ORDER BY time")
			if err != nil || len(result.Sets) != 2 || len(result.Sets[0].Rows) != 2 {
				t.Fatal("public query", err)
			}
			meta, err := contract.Require[contract.MetadataProvider](session)
			if err != nil {
				t.Fatal(err)
			}
			objects, err := meta.Browse(ctx, n)
			if err != nil || len(objects) != 1 || objects[0].Ref != n.Object("table", "cpu") {
				t.Fatal("qualified browse", err)
			}
			structure, err := meta.TableMetadata(ctx, objects[0].Ref)
			if err != nil || len(structure.Columns) != 6 {
				t.Fatal("qualified fields", err)
			}
			data, err := contract.ComposeData(session).ReserveDocument(objects[0].Ref)
			if err != nil {
				t.Fatal(err)
			}
			defer data.Close()
			runtime := data.Runtime()
			page, err := runtime.AdvancedLoader(ctx, p.ID, p.Database, "cpu", contract.DataOptions{Object: objects[0].Ref, Limit: 10})
			if err != nil || len(page.Rows) != 2 {
				t.Fatal("public grid", err)
			}
			if runtime.Saver != nil || runtime.Importer != nil || !runtime.Capabilities.Export {
				t.Fatal("unsupported mutation or missing export")
			}
			generation := session.Generation()
			if err = m.Disconnect(p.ID); err != nil {
				t.Fatal(err)
			}
			next, err := m.ConnectSession(ctx, p, parsed.Password)
			if err != nil || next.Generation() <= generation {
				t.Fatal("public generation not advanced", err)
			}
			if _, err = runtime.AdvancedLoader(ctx, p.ID, p.Database, "cpu", contract.DataOptions{Object: objects[0].Ref, Limit: 10}); !errors.Is(err, contract.ErrRevoked) {
				t.Fatal("old lease retargeted", err)
			}
			body, _ := json.Marshal(map[string]any{"mode": mode, "namespace": n, "result": result, "page": page, "structure": structure, "probe_did_not_publish": true, "original_lease_revoked": true, "generation_advanced": true, "profile": p})
			if strings.Contains(string(body), "Bearer ") || secret != "" && strings.Contains(string(body), secret) {
				t.Fatal("token leaked into public evidence")
			}
			if err = os.WriteFile(filepath.Join(os.Getenv("NYADB_INFLUX3_EVIDENCE"), "native151-runtime-"+mode+".json"), body, 0600); err != nil {
				t.Fatal(err)
			}
		})
	}
}
