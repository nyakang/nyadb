package localdb

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/victoriametrics"
)

func TestVictoriaMetricsNativeSavedProfilesRestartAndCapturedPolicy(t *testing.T) {
	if os.Getenv("NYADB_VICTORIAMETRICS_IT") != "1" {
		t.Skip("requires owned native VictoriaMetrics")
	}
	for _, mode := range []string{"http", "root", "anonymous", "tls", "require"} {
		t.Run(mode, func(t *testing.T) { verifySavedVictoriaMetrics(t, mode, false) })
	}
}

func TestVictoriaMetricsClusterNativeSavedProfilesOriginalTenant(t *testing.T) {
	if os.Getenv("NYADB_VM_CLUSTER_IT") != "1" {
		t.Skip("requires owned native VictoriaMetrics cluster")
	}
	for _, mode := range []string{"42", "43", "42:7", "42:8", "tls"} {
		t.Run(mode, func(t *testing.T) { verifySavedVictoriaMetrics(t, mode, true) })
	}
}

func verifySavedVictoriaMetrics(t *testing.T, mode string, cluster bool) {
	t.Helper()
	ctx := context.Background()
	endpoint, path := os.Getenv("NYADB_VM_ENDPOINT"), "/prometheus"
	metric, window, tenant := "native144_window", "7d", ""
	secret := os.Getenv("NYADB_VM_PASSWORD")
	if secret == "" {
		t.Fatal("native secret missing")
	}
	options := url.Values{"lookback": {window}, "connect_timeout": {"9"}, "request_timeout": {"35"}}
	if cluster {
		endpoint = os.Getenv("NYADB_VM_CLUSTER_ENDPOINT")
		metric = "tenant140_metric"
		tenant = mode
		if mode == "tls" {
			endpoint = os.Getenv("NYADB_VM_CLUSTER_TLS_ENDPOINT")
			tenant = "42:7"
		}
		path = "/select/" + tenant + "/prometheus"
	} else {
		switch mode {
		case "anonymous":
			endpoint = os.Getenv("NYADB_VM_ANONYMOUS_ENDPOINT")
			secret = ""
		case "root":
			path = "/"
		case "tls", "require":
			endpoint = os.Getenv("NYADB_VM_TLS_ENDPOINT")
		}
	}
	if mode == "tls" || mode == "require" {
		path = "/owned" + path
		if mode == "tls" {
			options.Set("ca_file", os.Getenv("NYADB_VM_CA"))
			options.Set("server_name", "vm.native")
		} else {
			options.Set("sslmode", "require")
		}
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		t.Fatal("missing native endpoint")
	}
	u.Path = path
	u.RawQuery = options.Encode()
	if secret != "" {
		u.User = url.UserPassword("fixture", secret)
	}
	parsed, err := connections.ParseVictoriaMetricsURI(u.String())
	if err != nil {
		t.Fatal("native URI rejected", err)
	}
	store, dbpath, db := openStore(t)
	p, err := store.Create(ctx, parsed.Profile)
	if err != nil {
		t.Fatal("profile save", err)
	}
	saved, err := encodeProfileOptions(p)
	if err != nil || secret != "" && strings.Contains(saved, secret) {
		t.Fatal("saved options leaked credential", err)
	}
	duplicate, err := connections.NewService(store).Duplicate(ctx, p.ID, "duplicate original")
	if err != nil || duplicate.ID == p.ID || duplicate.VictoriaMetricsOptions != p.VictoriaMetricsOptions {
		t.Fatal("duplicate lost original policy", err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dbpath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store = NewProfileStore(db)
	original := p
	p, err = store.Get(ctx, p.ID)
	if err != nil || !reflect.DeepEqual(original, p) {
		t.Fatal("restart changed original profile", err)
	}
	// Authentication policy is retained even when no credential has been loaded.
	if secret != "" {
		for _, bad := range []string{"", "incorrect-original-password"} {
			s, e := victoriametrics.OpenSession(ctx, p, bad)
			if e == nil || s != nil {
				if s != nil {
					s.Close()
				}
				t.Fatal("saved auth policy bypassed")
			}
			if strings.Contains(e.Error(), secret) {
				t.Fatal("credential leaked in failure")
			}
		}
	}
	if mode == "tls" {
		for _, mutate := range []func(*connections.Profile){func(p *connections.Profile) { p.VictoriaMetricsOptions.CAFile = "" }, func(p *connections.Profile) { p.VictoriaMetricsOptions.ServerName = "wrong.native" }} {
			bad := p
			mutate(&bad)
			s, e := victoriametrics.OpenSession(ctx, bad, secret)
			if e == nil || s != nil {
				if s != nil {
					s.Close()
				}
				t.Fatal("saved verification policy bypassed")
			}
		}
	}
	session, err := victoriametrics.OpenSession(ctx, p, parsed.Password)
	if err != nil {
		t.Fatal("saved profile open", err)
	}
	defer session.Close()
	metadata, err := contract.Require[contract.MetadataProvider](session)
	if err != nil {
		t.Fatal(err)
	}
	namespaces, err := metadata.Namespaces(ctx)
	n := contract.NamespaceRef{ProfileID: p.ID}
	if err != nil || len(namespaces) != 1 || namespaces[0].Ref != n || namespaces[0].Label != "metrics" {
		t.Fatal("native namespace changed", err)
	}
	objects, err := metadata.Browse(ctx, n)
	object := n.Object("metric", metric)
	if err != nil || !slices.ContainsFunc(objects, func(o contract.DBObject) bool { return o.Ref == object }) {
		t.Fatal("saved route metadata", err)
	}
	lease, err := contract.ComposeData(session).ReserveDocument(object)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	runtime := lease.Runtime()
	if !strings.HasSuffix(runtime.ReadDescription(contract.DataOptions{}), "[7d]") {
		t.Fatal("saved window ignored")
	}
	// Editing persisted settings cannot retarget an already opened document.
	changed := p
	changed.VictoriaMetricsOptions.APIPath = "/missing144"
	changed.VictoriaMetricsOptions.Lookback = "1ms"
	if _, err = store.Update(ctx, changed); err != nil {
		t.Fatal(err)
	}
	page, err := runtime.AdvancedLoader(ctx, p.ID, "metrics", metric, contract.DataOptions{Object: object, Limit: 10})
	expectedRows := 2
	if cluster {
		expectedRows = 1
	}
	if err != nil || len(page.Rows) != expectedRows {
		t.Fatal("captured original settings changed", err)
	}
	var receipt struct {
		Object contract.ObjectRef
		Query  victoriametrics.Receipt
	}
	if json.Unmarshal([]byte(page.NativeReadJSON), &receipt) != nil || receipt.Object != object || !receipt.Query.ResponseComplete {
		t.Fatal("missing original receipt")
	}
	expectedPath := strings.TrimRight(path, "/") + "/api/v1/query"
	fields, err := url.ParseQuery(receipt.Query.Form)
	if err != nil || receipt.Query.Path != expectedPath || !strings.HasSuffix(fields.Get("query"), "[7d]") {
		t.Fatal("saved original route or window lost")
	}
	var records []contract.DataExportRecord
	err = runtime.ExportStream(ctx, contract.DataExportRequest{Object: object, Options: contract.DataOptions{Object: object}}, func(row contract.DataExportRecord) error { records = append(records, row); return nil })
	if err != nil || len(records) != expectedRows {
		t.Fatal("saved profile export", err)
	}
	if cluster {
		index := slices.Index(page.Columns, "tenant")
		expected := map[string]string{"42": "1.25", "43": "2.25", "42:7": "3.25", "42:8": "4.25"}[tenant]
		if index < 0 || page.Rows[0][index].Text != tenant || page.Rows[0][1].Text != expected || records[0].Values[index].Text != tenant {
			t.Fatal("saved tenant isolation lost")
		}
	}
	if err = session.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.AdvancedLoader(ctx, p.ID, "metrics", metric, contract.DataOptions{Object: object, Limit: 10}); !errors.Is(err, contract.ErrRevoked) {
		t.Fatal("original data lease survived close", err)
	}
	// Future opens use the persisted edit and fail; the old route is never retried.
	fresh, err := store.Get(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	failed, err := victoriametrics.OpenSession(ctx, fresh, secret)
	if err == nil || failed != nil {
		if failed != nil {
			failed.Close()
		}
		t.Fatal("fresh profile ignored route edit")
	}
	if _, err = store.Update(ctx, p); err != nil {
		t.Fatal(err)
	}
	recovered, err := victoriametrics.OpenSession(ctx, p, secret)
	if err != nil {
		t.Fatal("explicit original recovery", err)
	}
	defer recovered.Close()
	q, err := contract.Require[contract.QueryProvider](recovered)
	if err != nil {
		t.Fatal(err)
	}
	query, err := q.ReserveQuery(144)
	if err != nil {
		t.Fatal(err)
	}
	defer query.Release()
	result, err := query.Execute(ctx, "metrics", metric+"[7d]")
	if err != nil || len(result.Sets) != 2 || len(result.Sets[0].Rows) != expectedRows {
		t.Fatal("recovered original route", err)
	}
	prefix := "native144"
	if cluster {
		prefix = "cluster144"
	}
	evidence := map[string]any{"mode": mode, "tenant": tenant, "profile": p, "original_receipt": receipt, "page": page, "exported": records, "recovered": result, "restart_preserved": true, "separate_secret": true, "captured_policy": true, "fresh_edit_rejected": true, "explicit_recovery": true, "old_lease_revoked": true, "duplicate_preserved": true, "public_provider": false}
	raw, err := json.MarshalIndent(evidence, "", "  ")
	if err != nil || secret != "" && strings.Contains(string(raw), secret) {
		t.Fatal("evidence leaked credential", err)
	}
	if err = os.WriteFile(filepath.Join(os.Getenv("NYADB_VM_EVIDENCE"), prefix+"-profile-"+strings.ReplaceAll(mode, ":", "_")+".json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}
