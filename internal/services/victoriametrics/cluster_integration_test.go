package victoriametrics

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func clusterConfig(t *testing.T, tenant string) (connections.VictoriaMetricsConfig, string) {
	t.Helper()
	if os.Getenv("NYADB_VM_CLUSTER_IT") != "1" {
		t.Skip("owned native cluster required")
	}
	return connections.VictoriaMetricsConfig{Endpoint: os.Getenv("NYADB_VM_CLUSTER_ENDPOINT"), APIPath: "/select/" + tenant + "/prometheus", Auth: "basic", Username: "fixture"}, os.Getenv("NYADB_VM_PASSWORD")
}
func clusterQuery(t *testing.T, c *Client, tenant string, value string) Receipt {
	t.Helper()
	result, r, e := c.Query(context.Background(), Query{Expression: "tenant140_metric[1h]", Time: os.Getenv("NYADB_VM_TIME")})
	if e != nil {
		t.Fatal(e, string(r.Body))
	}
	if len(result.Rows) != 1 || result.Rows[0][1] != value || result.Rows[0][column(result, "tenant")] != tenant {
		t.Fatal("cross-tenant result", tenant, result)
	}
	return r
}
func TestVictoriaMetricsClusterNativeTenantMetadataAndValues(t *testing.T) {
	receipts := map[string]Receipt{}
	for i, tenant := range []string{"42", "43", "42:7", "42:8"} {
		cfg, secret := clusterConfig(t, tenant)
		c, e := Open(context.Background(), cfg, secret)
		if e != nil {
			t.Fatal(e)
		}
		defer c.Close()
		receipts[tenant] = clusterQuery(t, c, tenant, strconv.Itoa(i+1)+".25")
		names, _, e := c.Metrics(context.Background())
		if e != nil || !slices.Contains(names, "tenant140_metric") {
			t.Fatal(names, e)
		}
		series, _, e := c.Series(context.Background(), "tenant140_metric")
		if e != nil || len(series) != 1 || series[0]["tenant"] != tenant {
			t.Fatal("cross-tenant metadata", e, series)
		}
		counts, _, e := c.SeriesCounts(context.Background())
		if e != nil || len(counts) != 1 || counts[0].Name != "tenant140_metric" || counts[0].Count != "1" {
			t.Fatal("cross-tenant statistics", e, counts)
		}
	}
	cfg, secret := clusterConfig(t, "999:3")
	empty, e := Open(context.Background(), cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	defer empty.Close()
	result, r, e := empty.Query(context.Background(), Query{Expression: "tenant140_metric[1h]"})
	if e != nil || len(result.Rows) != 0 {
		t.Fatal("absent tenant exposed another tenant", e)
	}
	receipts["999:3"] = r
	evidence(t, "cluster140-tenants.json", map[string]any{"receipts": receipts, "accounts_isolated": true, "projects_isolated": true, "metadata_isolated": true, "absent_tenant_empty": true})
}
func TestVictoriaMetricsClusterNativeSessionLeasePrefixIsolation(t *testing.T) {
	cfg, secret := clusterConfig(t, "42:7")
	s, e := OpenScopedSession(context.Background(), 140, cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	l, e := s.ReserveQuery(14001)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Release()
	cfg.APIPath = "/select/42:8/prometheus"
	other, e := OpenScopedSession(context.Background(), 141, cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	original, e := l.Execute(context.Background(), "metrics", "tenant140_metric[1h]")
	if e != nil || original.Sets[0].Rows[0][1].Text != "3.25" {
		t.Fatal(e, original)
	}
	if resultReceipt(t, original).Current.Path != "/select/42:7/prometheus/api/v1/query" {
		t.Fatal("caller changed captured prefix")
	}
	if _, e = s.Browse(context.Background(), contract.NamespaceRef{ProfileID: 141}); !errors.Is(e, ErrInvalid) {
		t.Fatal("foreign profile accepted", e)
	}
	foreign, e := other.ReserveQuery(14001)
	if e != nil {
		t.Fatal(e)
	}
	defer foreign.Release()
	different, e := foreign.Execute(context.Background(), "", "tenant140_metric[1h]")
	if e != nil || different.Sets[0].Rows[0][1].Text != "4.25" {
		t.Fatal("document IDs collided across original profiles", e)
	}
	next, e := l.Replace()
	if e != nil {
		t.Fatal(e)
	}
	defer next.Release()
	if e = next.Preconnect(context.Background()); e != nil {
		t.Fatal(e)
	}
	recovered, e := next.Execute(context.Background(), "", "tenant140_metric[1h]")
	if e != nil || recovered.Sets[0].Rows[0][1].Text != "3.25" {
		t.Fatal("replacement changed tenant", e)
	}
	if _, e = l.Execute(context.Background(), "", "42"); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal("old lease survived")
	}
	evidence(t, "cluster140-session.json", map[string]any{"original": original, "other": different, "replacement": recovered, "captured_tenant": true, "foreign_profile_rejected": true, "old_lease_revoked": true, "same_document_different_profiles": true})
}
func TestVictoriaMetricsClusterNativeTLSAuthAndProjectRoute(t *testing.T) {
	cfg, secret := clusterConfig(t, "42:7")
	cfg.Endpoint = os.Getenv("NYADB_VM_CLUSTER_TLS_ENDPOINT")
	cfg.APIPath = "/owned/select/42:7/prometheus"
	cfg.TLSMode = "verify-full"
	cfg.CAFile = os.Getenv("NYADB_VM_CA")
	c, e := Open(context.Background(), cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	r := clusterQuery(t, c, "42:7", "3.25")
	for _, mutate := range []func(*connections.VictoriaMetricsConfig){func(c *connections.VictoriaMetricsConfig) { c.CAFile = "" }, func(c *connections.VictoriaMetricsConfig) { c.ServerName = "wrong.native" }, func(c *connections.VictoriaMetricsConfig) { c.APIPath = "/select/42:7/prometheus" }} {
		bad := cfg
		mutate(&bad)
		client, e := Open(context.Background(), bad, secret)
		if e == nil || client != nil {
			t.Fatal("bad TLS or prefix accepted")
		}
	}
	wrong, e := Open(context.Background(), cfg, "wrong-password")
	if e == nil || wrong != nil {
		t.Fatal("native cluster auth bypass")
	}
	cfg.Auth = "none"
	cfg.Username = ""
	wrong, e = Open(context.Background(), cfg, "")
	if e == nil || wrong != nil {
		t.Fatal("anonymous cluster accepted")
	}
	evidence(t, "cluster140-tls.json", map[string]any{"query": r, "native_vmselect_tls": true, "bad_ca_name_prefix_password_rejected": true, "anonymous_rejected": true, "qualified_project_route": true})
}

func TestVictoriaMetricsClusterNativeDataOriginalTenantAndTLS(t *testing.T) {
	results := map[string]any{}
	for _, mode := range []string{"42", "42:7", "42:8", "tls"} {
		tenant := mode
		if mode == "tls" {
			tenant = "42:7"
		}
		cfg, secret := clusterConfig(t, tenant)
		if mode == "tls" {
			cfg.Endpoint = os.Getenv("NYADB_VM_CLUSTER_TLS_ENDPOINT")
			cfg.APIPath = "/owned/select/42:7/prometheus"
			cfg.TLSMode = "verify-full"
			cfg.CAFile = os.Getenv("NYADB_VM_CA")
		}
		s, e := OpenScopedSession(context.Background(), 1423, cfg, secret)
		if e != nil {
			t.Fatal(e)
		}
		defer s.Close()
		lease, e := s.ReserveDataDocument(s.Namespace("").Object("metric", "tenant140_metric"))
		if e != nil {
			t.Fatal(e)
		}
		defer lease.Close()
		runtime := lease.Runtime()
		object := s.Namespace("").Object("metric", "tenant140_metric")
		page, e := runtime.AdvancedLoader(context.Background(), 1423, "metrics", object.Name, contract.DataOptions{Object: object, Limit: 3})
		if e != nil || len(page.Rows) != 1 || page.Rows[0][3].Text != tenant {
			t.Fatal("cross tenant data page", e, page)
		}
		count, e := runtime.CountObservation(context.Background(), 1423, "metrics", object.Name)
		if e != nil || count.Value != 1 {
			t.Fatal(e, count)
		}
		if _, e = runtime.AdvancedLoader(context.Background(), 1424, "metrics", object.Name, contract.DataOptions{Object: object, Limit: 3}); !errors.Is(e, ErrInvalid) {
			t.Fatal("foreign profile data accepted", e)
		}
		var exported []contract.DataExportRecord
		request := contract.DataExportRequest{Object: object, Options: contract.DataOptions{Object: object}}
		if e = runtime.ExportStream(context.Background(), request, func(record contract.DataExportRecord) error { exported = append(exported, record); return nil }); e != nil || len(exported) != 1 || exported[0].Values[3].Text != tenant {
			t.Fatal("cross tenant export", e, exported)
		}
		request.Rows = page.RowSnapshots
		if e = runtime.ExportStream(context.Background(), request, func(record contract.DataExportRecord) error {
			if record.Values[3].Text != tenant {
				t.Fatal("selected tenant changed")
			}
			return nil
		}); e != nil {
			t.Fatal(e)
		}
		results[mode] = map[string]any{"page": page, "count": count, "exported": exported}

	}
	evidence(t, "cluster142-data.json", map[string]any{"tenant_data_isolated": true, "original_tls_route": true, "readbacks": results})
}
