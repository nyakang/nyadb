package influxdb3

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/nyakang/nyadb/internal/services/connections"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func nativeConfig(t *testing.T, mode string) (connections.InfluxDB3Config, string) {
	t.Helper()
	if os.Getenv("NYADB_INFLUXDB3_IT") != "1" {
		t.Skip("requires owned real InfluxDB3")
	}
	c := connections.InfluxDB3Config{Endpoint: os.Getenv("NYADB_INFLUX3_" + strings.ToUpper(mode) + "_ENDPOINT"), Auth: "token", Database: "original146"}
	secret := os.Getenv("NYADB_INFLUX3_" + strings.ToUpper(mode) + "_TOKEN")
	if mode == "anonymous" {
		c.Auth = "none"
	}
	if mode == "tls" {
		c.CAFile = os.Getenv("NYADB_INFLUX3_CA")
		c.ServerName = "influx.native"
	}
	if c.Endpoint == "" || c.Auth == "token" && secret == "" {
		t.Fatal("incomplete native fixture")
	}
	return c, secret
}
func evidence(t *testing.T, name string, v any) {
	t.Helper()
	p := os.Getenv("NYADB_INFLUX3_EVIDENCE")
	if p == "" {
		t.Fatal("missing evidence path")
	}
	raw, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(p, name+".json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
func openNative(t *testing.T, cfg connections.InfluxDB3Config, secret string) (*Client, []Receipt) {
	t.Helper()
	c, receipts, e := Open(context.Background(), cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(c.Close)
	return c, receipts
}

func TestInfluxDB3NativeMetadataQueryAndOriginalReceipts(t *testing.T) {
	for _, mode := range []string{"http", "anonymous", "tls"} {
		t.Run(mode, func(t *testing.T) {
			cfg, secret := nativeConfig(t, mode)
			c, probe := openNative(t, cfg, secret)
			ctx := context.Background()
			databases, dr, e := c.Databases(ctx)
			if e != nil {
				t.Fatal(e)
			}
			found := false
			for _, n := range databases {
				found = found || n == "original146"
			}
			if !found {
				t.Fatal(databases)
			}
			tables, tr, e := c.Tables(ctx, "original146")
			if e != nil || len(tables) != 1 || tables[0].Name != "cpu" || tables[0].Schema != "iox" || tables[0].Catalog != "public" {
				t.Fatal(tables, e)
			}
			columns, cr, e := c.Columns(ctx, "original146", "cpu")
			if e != nil || len(columns) != 6 {
				t.Fatal(columns, e)
			}
			typed := map[string]Column{}
			for _, col := range columns {
				typed[col.Name] = col
			}
			if typed["time"].Nullable || typed["integer"].DataType != "Int64" || typed["site"].DataType != "Dictionary(Int32, Utf8)" {
				t.Fatal(typed)
			}
			rows, r, e := c.Query(ctx, "original146", "SELECT * FROM cpu ORDER BY time")
			if e != nil || len(rows) != 2 {
				t.Fatal(e)
			}
			for i, want := range []string{"9007199254740993", "9223372036854775807"} {
				v, ok := rows[i].Get("integer")
				if !ok || string(v) != want {
					t.Fatal("integer lost precision")
				}
			}
			v, _ := rows[1].Get("time")
			if !strings.Contains(string(v), ".123456789") {
				t.Fatal("nanoseconds lost")
			}
			empty, er, e := c.Query(ctx, "original146", "SELECT * FROM cpu WHERE false")
			if e != nil || len(empty) != 0 {
				t.Fatal("empty native result", e)
			}
			nullable, nr, e := c.Query(ctx, "original146", "SELECT CAST(NULL AS BIGINT) AS empty, 18446744073709551615::BIGINT UNSIGNED AS big")
			if e != nil || len(nullable) != 1 {
				t.Fatal(e)
			}
			big, _ := nullable[0].Get("big")
			if string(big) != "18446744073709551615" {
				t.Fatal("unsigned lost precision")
			}
			if _, ok := nullable[0].Get("empty"); ok {
				t.Fatal("native omitted-null property invented")
			}
			clone := r.Clone()
			clone.Body[0] = '!'
			clone.Request[0] = '!'
			if r.Body[0] != '[' || r.Request[0] != '{' {
				t.Fatal("receipt aliased")
			}
			var request map[string]string
			if json.Unmarshal(r.Request, &request) != nil || request["db"] != "original146" || request["q"] != "SELECT * FROM cpu ORDER BY time" || request["format"] != "json" {
				t.Fatal("request changed")
			}
			evidence(t, "native146-query-"+mode, map[string]any{"mode": mode, "probe": probe, "databases": databases, "database_receipt": dr, "tables": tables, "table_receipt": tr, "columns": columns, "column_receipt": cr, "rows": rows, "query_receipt": r, "empty": empty, "empty_receipt": er, "nullable": nullable, "nullable_receipt": nr})
		})
	}
}

func TestInfluxDB3NativeAuthenticationTLSAndCapturedPolicy(t *testing.T) {
	cfg, secret := nativeConfig(t, "http")
	bad := cfg
	bad.Auth = "none"
	c, denied, e := Open(context.Background(), bad, "")
	var httpErr *HTTPError
	if c != nil || !errors.As(e, &httpErr) || httpErr.Status != 401 || len(denied) != 1 || !denied[0].ResponseComplete {
		t.Fatal("native authentication not enforced", e)
	}
	c, wrong, e := Open(context.Background(), cfg, "wrong-token")
	if c != nil || !errors.As(e, &httpErr) || httpErr.Status != 401 {
		t.Fatal("wrong token accepted", e)
	}
	cfg.Database = ""
	auto, discovery := openNative(t, cfg, secret)
	if len(discovery) != 2 {
		t.Fatal("no native discovery")
	}
	auto.Close()
	cfg, secret = nativeConfig(t, "tls")
	original, e := os.ReadFile(cfg.CAFile)
	if e != nil {
		t.Fatal(e)
	}
	ca := filepath.Join(t.TempDir(), "original.pem")
	if e = os.WriteFile(ca, original, 0600); e != nil {
		t.Fatal(e)
	}
	cfg.CAFile = ca
	captured, probe := openNative(t, cfg, secret)
	if e = os.WriteFile(ca, []byte("replaced invalid certificate"), 0600); e != nil {
		t.Fatal(e)
	}
	_, receipt, e := captured.Query(context.Background(), "original146", "SELECT 1")
	if e != nil {
		t.Fatal("original TLS changed", e)
	}
	if c, _, e = Open(context.Background(), cfg, secret); c != nil || !errors.Is(e, ErrTLS) {
		t.Fatal("fresh client ignored changed CA", e)
	}
	cfg.CAFile = os.Getenv("NYADB_INFLUX3_CA")
	cfg.ServerName = "wrong.native"
	if c, _, e = Open(context.Background(), cfg, secret); c != nil || !errors.Is(e, ErrTLS) {
		t.Fatal("hostname mismatch accepted", e)
	}
	cfg.CAFile = ""
	cfg.ServerName = ""
	cfg.TLSMode = "require"
	insecure, require := openNative(t, cfg, secret)
	insecure.Close()
	cfg, secret = nativeConfig(t, "http")
	cfg.APIPath = "/wrong"
	if c, wrongRoute, e := Open(context.Background(), cfg, secret); c != nil || e == nil || len(wrongRoute) != 1 || wrongRoute[0].Status != 404 {
		t.Fatal("bad route silently fell back", e)
	}
	cfg, secret = nativeConfig(t, "http")
	cfg.Endpoint = os.Getenv("NYADB_INFLUX3_FAULT_ENDPOINT")
	cfg.APIPath, cfg.URLParams = "/owned/influx", "trace=1"
	prefixed, prefixProbe := openNative(t, cfg, secret)
	cfg.APIPath = "/wrong"
	_, prefixReceipt, e := prefixed.Query(context.Background(), "original146", "SELECT 1")
	if e != nil || prefixReceipt.Path != "/owned/influx/api/v3/query_sql?trace=1" {
		t.Fatal("original proxy path or query parameters changed", e)
	}
	evidence(t, "native146-auth", map[string]any{"prefix_probe": prefixProbe, "prefix_query": prefixReceipt, "denied": denied, "wrong_token": wrong, "discovery": discovery, "captured_tls_probe": probe, "captured_tls_query": receipt, "explicit_require": require, "original_ca_preserved": true, "invalid_ca_rejected": true, "hostname_rejected": true, "bad_route_no_fallback": true})
}

func TestInfluxDB3NativeBoundsAndOriginalHTTPFailures(t *testing.T) {
	cfg, secret := nativeConfig(t, "http")
	c, _ := openNative(t, cfg, secret)
	ctx := context.Background()
	_, native, e := c.Query(ctx, "original146", "invalid query")
	var httpErr *HTTPError
	if !errors.As(e, &httpErr) || native.Status != 500 || !native.ResponseComplete || !bytes.Contains(native.Body, []byte("query error")) {
		t.Fatal("native error lost", e)
	}
	if _, _, e = c.Query(ctx, "original146", "SELECT 1"); e != nil {
		t.Fatal("complete native error retired client", e)
	}
	_, pre, e := c.Query(ctx, "original146", strings.Repeat(" ", RequestLimit+1))
	if e == nil || pre.Submitted {
		t.Fatal("oversized request submitted")
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	_, pre, e = c.Query(cancelCtx, "original146", "SELECT 1")
	if !errors.Is(e, context.Canceled) || pre.Submitted || !c.Alive() {
		t.Fatal("preflight cancellation retired client")
	}
	_, rowsBounded, e := c.Query(ctx, "original146", "SELECT unnest(range(0, 100001)) AS n")
	if !errors.Is(e, ErrBounds) || !rowsBounded.ResponseComplete || !c.Alive() {
		t.Fatal("complete native row bound lost its original receipt", e)
	}
	if e = os.WriteFile(filepath.Join(os.Getenv("NYADB_INFLUX3_EVIDENCE"), "native146-row-bounded-body.json"), rowsBounded.Body, 0600); e != nil {
		t.Fatal(e)
	}
	rowsBounded.Body = nil
	_, bounded, e := c.Query(ctx, "original146", "SELECT repeat('x', 16777217) AS oversized")
	if !errors.Is(e, ErrBounds) || !errors.Is(e, ErrRetired) || bounded.ResponseComplete || len(bounded.Body) != ResponseLimit || c.Alive() {
		t.Fatal("native response bound not enforced", e)
	}
	// Keep the original bytes in a separate file so error evidence stays usable.
	if e = os.WriteFile(filepath.Join(os.Getenv("NYADB_INFLUX3_EVIDENCE"), "native146-bounded-body.json.part"), bounded.Body, 0600); e != nil {
		t.Fatal(e)
	}
	bounded.Body = nil
	evidence(t, "native146-errors", map[string]any{"row_bounded": rowsBounded, "original_rows": RowLimit + 1, "native_error": native, "bounded": bounded, "original_bounded_bytes": ResponseLimit, "preflight_not_submitted": true, "preflight_did_not_retire": true})
}

func TestInfluxDB3NativeOriginalReadLossCancelCloseAndRecovery(t *testing.T) {
	for _, mode := range []string{"loss", "cancel", "close", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			cfg, secret := nativeConfig(t, "http")
			cfg.Endpoint = os.Getenv("NYADB_INFLUX3_FAULT_ENDPOINT")
			if cfg.Endpoint == "" {
				t.Fatal("missing original native gateway")
			}
			if mode == "timeout" {
				cfg.RequestTimeoutSeconds = 2
			}
			c, _ := openNative(t, cfg, secret)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type result struct {
				Receipt Receipt
				Err     error
			}
			done := make(chan result, 1)
			go func() {
				_, r, e := c.Query(ctx, "original146", "/* fault146-"+mode+" */ SELECT * FROM cpu ORDER BY time")
				done <- result{r, e}
			}()
			path := filepath.Join(os.Getenv("NYADB_INFLUX3_EVIDENCE"), "fault146-"+mode+".json")
			end := time.Now().Add(45 * time.Second)
			for time.Now().Before(end) {
				if _, e := os.Stat(path); e == nil {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			if _, e := os.Stat(path); e != nil {
				t.Fatal("original native response not observed")
			}
			closed := make(chan struct{})
			switch mode {
			case "cancel":
				cancel()
			case "close":
				go func() { c.Close(); close(closed) }()
			}
			var original result
			select {
			case original = <-done:
			case <-time.After(15 * time.Second):
				t.Fatal("original reader did not acknowledge")
			}
			if !errors.Is(original.Err, ErrRetired) || !original.Receipt.Submitted || original.Receipt.ResponseComplete || c.Alive() {
				t.Fatal("interrupted lease survived", original.Err)
			}
			if mode == "close" {
				select {
				case <-closed:
				case <-time.After(time.Second):
					t.Fatal("close did not settle")
				}
			}
			_, replay, e := c.Query(context.Background(), "original146", "SELECT 1")
			if !errors.Is(e, ErrRetired) || replay.Submitted {
				t.Fatal("retired request replayed")
			}
			recovered, _ := openNative(t, cfg, secret)
			_, fresh, e := recovered.Query(context.Background(), "original146", "SELECT 1")
			if e != nil || !fresh.ResponseComplete {
				t.Fatal("explicit recovery failed", e)
			}
			evidence(t, "native146-"+mode, map[string]any{"original": original.Receipt, "recovered": fresh, "original_acknowledged": true, "retired_not_replayed": true, "explicit_new_client": true})
		})
	}
}
