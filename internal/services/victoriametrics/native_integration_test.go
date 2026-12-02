package victoriametrics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/nyakang/nyadb/internal/services/connections"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func nativeConfig(t *testing.T) (connections.VictoriaMetricsConfig, string) {
	t.Helper()
	if os.Getenv("NYADB_VICTORIAMETRICS_IT") != "1" {
		t.Skip("owned native fixture required")
	}
	return connections.VictoriaMetricsConfig{Endpoint: os.Getenv("NYADB_VM_ENDPOINT"), Auth: "basic", Username: "fixture"}, os.Getenv("NYADB_VM_PASSWORD")
}
func nativeClient(t *testing.T) *Client {
	t.Helper()
	cfg, secret := nativeConfig(t)
	c, e := Open(context.Background(), cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(c.Close)
	return c
}
func evidence(t *testing.T, name string, value any) {
	t.Helper()
	raw, e := json.MarshalIndent(value, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(os.Getenv("NYADB_VM_EVIDENCE"), name), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
func query(t *testing.T, c *Client, expression string) (Result, Receipt) {
	t.Helper()
	result, r, e := c.Query(context.Background(), Query{Expression: expression, Time: os.Getenv("NYADB_VM_TIME")})
	if e != nil {
		t.Fatal(e, r.Status, string(r.Body))
	}
	return result, r
}
func column(result Result, name string) int {
	return slices.IndexFunc(result.Columns, func(c Column) bool { return c.Name == name })
}

func TestVictoriaMetricsNativeAuthenticationAndCompatibilityVersion(t *testing.T) {
	cfg, secret := nativeConfig(t)
	for _, value := range []string{"wrong-password", ""} {
		bad := cfg
		if value == "" {
			bad.Auth = "none"
			bad.Username = ""
		}
		c, e := Open(context.Background(), bad, value)
		if e == nil || c != nil {
			t.Fatal("native auth bypass")
		}
		if strings.Contains(e.Error(), secret) {
			t.Fatal("secret leaked")
		}
	}
	c := nativeClient(t)
	original := c.BuildInfo()
	var response map[string]any
	if decodeData(original, &response) != nil || response["version"] != "2.24.0" {
		t.Fatal("compatibility observation changed", response)
	}
	original.Body[0] = 'x'
	if c.BuildInfo().Body[0] != '{' {
		t.Fatal("build response shared")
	}
	anonymous, e := Open(context.Background(), connections.VictoriaMetricsConfig{Endpoint: os.Getenv("NYADB_VM_ANONYMOUS_ENDPOINT"), APIPath: "/"}, "")
	if e != nil {
		t.Fatal(e)
	}
	defer anonymous.Close()
	result, r := query(t, anonymous, "native138_metric")
	if len(result.Rows) != 2 {
		t.Fatal(result)
	}
	evidence(t, "native138-auth.json", map[string]any{"buildinfo": c.BuildInfo(), "anonymous": r, "native_authentication_enforced": true, "compatibility_not_product_version": true, "anonymous_rows": len(result.Rows)})
}
func TestVictoriaMetricsNativeMetadataAndSeriesCounts(t *testing.T) {
	c := nativeClient(t)
	names, nr, e := c.Metrics(context.Background())
	if e != nil || !slices.Contains(names, "native138_metric") {
		t.Fatal(e, names)
	}
	series, sr, e := c.Series(context.Background(), "native138_metric")
	if e != nil || len(series) != 2 {
		t.Fatal(e, series)
	}
	counts, cr, e := c.SeriesCounts(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	i := slices.IndexFunc(counts, func(c SeriesCount) bool { return c.Name == "native138_metric" })
	if i < 0 || counts[i].Count != "2" {
		t.Fatal(counts)
	}
	missing, _, e := c.Series(context.Background(), "absent\"} or native138_metric #")
	if e != nil || len(missing) != 0 {
		t.Fatal("selector escaped incorrectly", e, missing)
	}
	ranged, e := c.MetricRangeQuery("native138_metric")
	if e != nil || ranged != "{__name__=\"native138_metric\"}[1h]" {
		t.Fatal(e, ranged)
	}
	evidence(t, "native138-metadata.json", map[string]any{"names": names, "names_receipt": nr, "series": series, "series_receipt": sr, "counts": counts, "counts_receipt": cr, "series_not_sample_count": true, "metric_selector_escaped": true})
}
func TestVictoriaMetricsNativeQueryValuesAndLabelCollisions(t *testing.T) {
	c := nativeClient(t)
	vector, vr := query(t, c, "native138_metric")
	matrix, mr := query(t, c, "native138_metric[1h]")
	if len(vector.Rows) != 2 || len(matrix.Rows) != 3 || matrix.Type != "matrix" || !strings.HasPrefix(mr.ContentType, "application/stream+json") {
		t.Fatal("actual result shape changed", len(vector.Rows), len(matrix.Rows), mr.ContentType)
	}
	expected := []string{"sample_timestamp_2", "sample_value", "metric_name", "metric", "sample_timestamp", "site", "timestamp", "value"}
	names := []string{}
	for _, c := range matrix.Columns {
		names = append(names, c.Name)
	}
	if !slices.Equal(names, expected) {
		t.Fatal(names)
	}
	exact := false
	unicode := false
	fractional := false
	for _, row := range matrix.Rows {
		timestamp, ok := row[0].(json.Number)
		if !ok {
			t.Fatal("timestamp converted")
		}
		fractional = fractional || strings.Contains(string(timestamp), ".")
		if row[column(matrix, "site")] == "second" {
			exact = row[1] == "9007199254740992"
			if row[column(matrix, "timestamp")] != nil {
				t.Fatal("missing label not null")
			}
		}
		if row[column(matrix, "site")] == "中文" {
			unicode = true
			if row[column(matrix, "timestamp")] != "label-time" || row[column(matrix, "value")] != "label-value" {
				t.Fatal(row)
			}
		}
	}
	if !exact || !unicode || !fractional {
		t.Fatal("native values lost", matrix)
	}
	before := bytes.Clone(mr.Body)
	matrix.Rows[0][1] = "mutated"
	if !bytes.Equal(mr.Body, before) {
		t.Fatal("projection changed original response")
	}
	constants, scalar := query(t, c, "scalar(42)")
	if len(constants.Rows) != 1 || constants.Rows[0][1] != "42" {
		t.Fatal(constants)
	}
	infinity, ir := query(t, c, "1/0")
	if len(infinity.Rows) != 1 || infinity.Rows[0][1] != "+Inf" {
		t.Fatal(infinity)
	}
	empty, er := query(t, c, "native138_missing")
	if len(empty.Rows) != 0 {
		t.Fatal(empty)
	}
	evidence(t, "native138-query.json", map[string]any{"vector": vr, "matrix": mr, "scalar_expression": scalar, "infinity": ir, "empty": er, "native_numeric_rounding_preserved": exact, "decimal_timestamp_preserved": fractional, "label_collisions_preserved": true, "native_scalar_expression_type": constants.Type})
}
func TestVictoriaMetricsNativeBusinessErrorsAndPreflightBounds(t *testing.T) {
	c := nativeClient(t)
	_, r, e := c.Query(context.Background(), Query{Expression: "bad("})
	var httpError *HTTPError
	if !errors.As(e, &httpError) || r.Status != 422 || !r.ResponseComplete || !bytes.Contains(r.Body, []byte("errorType")) || !c.Alive() {
		t.Fatal("native error discarded", e, r)
	}
	ok, _ := query(t, c, "42")
	if len(ok.Rows) != 1 {
		t.Fatal(ok)
	}
	_, tooBig, e := c.Query(context.Background(), Query{Expression: strings.Repeat("a", RequestLimit+1)})
	if !errors.Is(e, ErrBounds) || tooBig.Submitted {
		t.Fatal("oversized request sent")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, notSent, e := c.Query(ctx, Query{Expression: "42"})
	if !errors.Is(e, context.Canceled) || notSent.Submitted || !c.Alive() {
		t.Fatal("preflight cancellation retired client", e)
	}
	evidence(t, "native138-errors.json", map[string]any{"native_error": r, "preflight_bounds": true, "preflight_cancel": true, "corrected_query_works": true})
}
func TestVictoriaMetricsNativeTLSCapturedCAAndPrefix(t *testing.T) {
	cfg, secret := nativeConfig(t)
	cfg.Endpoint = os.Getenv("NYADB_VM_TLS_ENDPOINT")
	cfg.APIPath = "/owned/prometheus"
	cfg.TLSMode = "verify-full"
	cfg.CAFile = os.Getenv("NYADB_VM_CA")
	c, e := Open(context.Background(), cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	result, r := query(t, c, "native138_metric")
	if len(result.Rows) != 2 || r.Path != "/owned/prometheus/api/v1/query" {
		t.Fatal(r.Path, result)
	}
	for _, mutate := range []func(*connections.VictoriaMetricsConfig){func(c *connections.VictoriaMetricsConfig) { c.CAFile = "" }, func(c *connections.VictoriaMetricsConfig) { c.ServerName = "wrong.native" }, func(c *connections.VictoriaMetricsConfig) { c.APIPath = "/other/prometheus" }} {
		bad := cfg
		mutate(&bad)
		client, e := Open(context.Background(), bad, secret)
		if e == nil || client != nil {
			t.Fatal("TLS or prefix accepted")
		}
	}
	wrong, e := Open(context.Background(), cfg, "wrong-password")
	if e == nil || wrong != nil {
		t.Fatal("native TLS auth bypass")
	}
	der := cfg
	der.CAFile = os.Getenv("NYADB_VM_CA_DER")
	dc, e := Open(context.Background(), der, secret)
	if e != nil {
		t.Fatal(e)
	}
	dc.Close()
	only := cfg
	only.TLSMode = "require"
	only.CAFile = ""
	uc, e := Open(context.Background(), only, secret)
	if e != nil {
		t.Fatal(e)
	}
	uc.Close()
	original, e := os.ReadFile(cfg.CAFile)
	if e != nil {
		t.Fatal(e)
	}
	copyPath := filepath.Join(t.TempDir(), "ca.pem")
	if e = os.WriteFile(copyPath, original, 0600); e != nil {
		t.Fatal(e)
	}
	captured := cfg
	captured.CAFile = copyPath
	bound, e := Open(context.Background(), captured, secret)
	if e != nil {
		t.Fatal(e)
	}
	defer bound.Close()
	if e = os.WriteFile(copyPath, []byte("replaced"), 0600); e != nil {
		t.Fatal(e)
	}
	query(t, bound, "42")
	next, e := Open(context.Background(), captured, secret)
	if e == nil || next != nil {
		t.Fatal("new connection reused captured policy")
	}
	evidence(t, "native138-tls.json", map[string]any{"native_tls": true, "query": r, "captured_ca_bytes": true, "der_ca": true, "bad_ca_name_password_prefix_rejected": true, "explicit_require": true})
}
func TestVictoriaMetricsNativeOriginalLossCancelCloseAndRecovery(t *testing.T) {
	for _, mode := range []string{"loss", "cancel", "close", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			cfg, secret := nativeConfig(t)
			cfg.Endpoint = os.Getenv("NYADB_VM_FAULT_ENDPOINT")
			if mode == "timeout" {
				cfg.RequestTimeoutSeconds = 1
			}
			c, e := Open(context.Background(), cfg, secret)
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			q := Query{Expression: "label_set(native138_metric,\"fault\",\"fault138-" + mode + "\")", Time: os.Getenv("NYADB_VM_TIME")}
			type outcome struct {
				r Receipt
				e error
			}
			done := make(chan outcome, 1)
			go func() { _, r, e := c.Query(ctx, q); done <- outcome{r, e} }()
			deadline := time.Now().Add(10 * time.Second)
			for {
				if _, e := os.Stat(filepath.Join(os.Getenv("NYADB_VM_EVIDENCE"), "fault138-"+mode+".json")); e == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("native query not observed")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if mode == "cancel" || mode == "close" {
				_, _, busy := c.Query(context.Background(), Query{Expression: "42"})
				if !errors.Is(busy, ErrBusy) {
					t.Fatal("overlapping original read", busy)
				}
			}
			if mode == "cancel" {
				cancel()
			}
			if mode == "close" {
				c.Close()
			}
			var got outcome
			select {
			case got = <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("original reader did not acknowledge")
			}
			if !errors.Is(got.e, ErrRetired) || !got.r.Submitted || got.r.ResponseComplete || c.Alive() {
				t.Fatal(got.e, got.r)
			}
			_, blocked, e := c.Query(context.Background(), q)
			if !errors.Is(e, ErrRetired) || blocked.Submitted {
				t.Fatal("retired client resubmitted")
			}
			recovered := nativeClient(t)
			result, receipt := query(t, recovered, "native138_metric")
			if len(result.Rows) != 2 {
				t.Fatal(result)
			}
			evidence(t, "native138-"+mode+".json", map[string]any{"interrupted": got.r, "readback": receipt, "original_reader_returned": true, "explicit_recovery": true, "no_write_uncertainty": true})
		})
	}
}
func TestVictoriaMetricsNativeResponseAndProjectionBounds(t *testing.T) {
	c := nativeClient(t)
	_, r, e := c.Query(context.Background(), Query{Expression: "native138_many[1h]", Time: os.Getenv("NYADB_VM_TIME")})
	if !errors.Is(e, ErrBounds) || !errors.Is(e, ErrRetired) || r.ResponseComplete || len(r.Body) != ResponseLimit || c.Alive() {
		t.Fatal("oversized native response accepted", e, len(r.Body), r.ResponseComplete)
	}
	recovered := nativeClient(t)
	_, complete, e := recovered.Query(context.Background(), Query{Expression: "native138_many[110s]", Time: os.Getenv("NYADB_VM_MANY_TIME")})
	if !errors.Is(e, ErrBounds) || !complete.ResponseComplete || !recovered.Alive() {
		t.Fatal("projection bound changed original response", e, len(complete.Body), complete.ResponseComplete)
	}
	evidence(t, "native138-bounds.json", map[string]any{"response_bytes": len(r.Body), "response_complete": r.ResponseComplete, "projection_response_bytes": len(complete.Body), "projection_response_complete": complete.ResponseComplete, "bounded_native_read": true})
}
