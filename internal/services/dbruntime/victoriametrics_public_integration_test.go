package dbruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestVictoriaMetricsNativeBuiltinProfilesAndGenerations(t *testing.T) {
	if os.Getenv("NYADB_VICTORIAMETRICS_IT") != "1" {
		t.Skip("owned native VictoriaMetrics required")
	}
	for _, mode := range []string{"http", "tls", "anonymous"} {
		t.Run(mode, func(t *testing.T) { verifyVictoriaMetricsBuiltin(t, mode, false) })
	}
}
func TestVictoriaMetricsClusterNativeBuiltinTenantGenerations(t *testing.T) {
	if os.Getenv("NYADB_VM_CLUSTER_IT") != "1" {
		t.Skip("owned native cluster required")
	}
	for _, mode := range []string{"42", "42:7", "42:8", "tls"} {
		t.Run(mode, func(t *testing.T) { verifyVictoriaMetricsBuiltin(t, mode, true) })
	}
}
func verifyVictoriaMetricsBuiltin(t *testing.T, mode string, cluster bool) {
	ctx := context.Background()
	endpoint := os.Getenv("NYADB_VM_ENDPOINT")
	path := "/prometheus"
	secret := os.Getenv("NYADB_VM_PASSWORD")
	metric := "native144_window"
	count := 2
	if secret == "" {
		t.Fatal("fixture credential missing")
	}
	if cluster {
		endpoint = os.Getenv("NYADB_VM_CLUSTER_ENDPOINT")
		tenant := mode
		if tenant == "tls" {
			tenant = "42:7"
		}
		path = "/select/" + tenant + "/prometheus"
		metric = "tenant140_metric"
		count = 1
	}
	values := url.Values{"lookback": {"7d"}}
	scheme := "victoriametrics"
	if mode == "tls" {
		endpoint = os.Getenv("NYADB_VM_TLS_ENDPOINT")
		if cluster {
			endpoint = os.Getenv("NYADB_VM_CLUSTER_TLS_ENDPOINT")
		}
		path = "/owned" + path
		scheme = "victoriametricss"
		values.Set("ca_file", os.Getenv("NYADB_VM_CA"))
		values.Set("server_name", "vm.native")
	}
	if mode == "anonymous" {
		endpoint = os.Getenv("NYADB_VM_ANONYMOUS_ENDPOINT")
		secret = ""
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		t.Fatal("fixture endpoint missing")
	}
	u.Scheme, u.Path, u.RawQuery = scheme, path, values.Encode()
	if secret != "" {
		u.User = url.UserPassword("fixture", secret)
	}
	parsed, err := connections.ParseURI(u.String())
	if err != nil {
		t.Fatal("public URI", err)
	}
	p := parsed.Profile
	p.ID = 14501
	m := New()
	RegisterBuiltins(m, nil)
	defer m.Close()
	if err = m.Test(ctx, p, parsed.Password); err != nil || m.IsConnected(p.ID) {
		t.Fatal("probe published or failed", err)
	}
	if secret != "" {
		if err = m.Test(ctx, p, "incorrect-fixture-password"); err == nil || m.IsConnected(p.ID) {
			t.Fatal("native auth bypass or published failed probe")
		}
	}
	s, err := m.ConnectSession(ctx, p, parsed.Password)
	if err != nil {
		t.Fatal(err)
	}
	n := contract.NamespaceRef{ProfileID: p.ID}
	if m.Namespace(p.ID, "metrics") != n || m.Namespace(p.ID, "") != n || m.Namespace(p.ID, "invented").ProfileID != 0 {
		t.Fatal("public namespace identity changed")
	}
	caps := s.Capabilities()
	if !caps.Query || !caps.Metadata || !caps.Documents || !caps.Export || caps.EditableTables || caps.DesignTables || caps.Import || caps.JSONL {
		t.Fatal("unsupported capability exposed")
	}
	q, err := contract.Require[contract.QueryProvider](s)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := q.ReserveQuery(14501)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	result, err := lease.Execute(ctx, "metrics", metric+"[7d]")
	if err != nil || len(result.Sets) != 2 || len(result.Sets[0].Rows) != count {
		t.Fatal("public MetricsQL", err)
	}
	object := n.Object("metric", metric)
	doc, err := contract.ComposeData(s).ReserveDocument(object)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	runtime := doc.Runtime()
	page, err := runtime.AdvancedLoader(ctx, p.ID, "metrics", metric, contract.DataOptions{Object: object, Limit: 10})
	if err != nil || len(page.Rows) != count || runtime.Saver != nil || runtime.Importer != nil {
		t.Fatal("public sample grid", err)
	}
	var exported []contract.DataExportRecord
	if err = runtime.ExportStream(ctx, contract.DataExportRequest{Object: object, Options: contract.DataOptions{Object: object}}, func(r contract.DataExportRecord) error { exported = append(exported, r); return nil }); err != nil || len(exported) != count {
		t.Fatal("public export", err)
	}
	generation := s.Generation()
	if err = m.Disconnect(p.ID); err != nil {
		t.Fatal(err)
	}
	next, err := m.ConnectSession(ctx, p, parsed.Password)
	if err != nil || next.Generation() <= generation {
		t.Fatal("public generation not advanced", err)
	}
	if _, err = runtime.AdvancedLoader(ctx, p.ID, "metrics", metric, contract.DataOptions{Object: object, Limit: 10}); !errors.Is(err, contract.ErrRevoked) {
		t.Fatal("old data lease revived", err)
	}
	if _, err = lease.Execute(ctx, "metrics", metric); !errors.Is(err, contract.ErrRevoked) {
		t.Fatal("old query lease revived", err)
	}
	prefix := "native145"
	if cluster {
		prefix = "cluster145"
	}
	raw, err := json.Marshal(map[string]any{"mode": mode, "public_provider": true, "profile": p, "object": object, "page": page, "exported": exported, "result": result, "generation": generation, "replacement_generation": next.Generation(), "probe_unpublished": true, "old_leases_revoked": true, "native_namespace_preserved": true})
	if err != nil || secret != "" && strings.Contains(string(raw), secret) {
		t.Fatal("receipt leaked credential", err)
	}
	if err = os.WriteFile(filepath.Join(os.Getenv("NYADB_VM_EVIDENCE"), prefix+"-runtime-"+strings.ReplaceAll(mode, ":", "_")+".json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
