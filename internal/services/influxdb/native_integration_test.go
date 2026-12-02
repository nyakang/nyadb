package influxdb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
)

type nativeCase struct {
	Name, Secret, Database string
	Config                 connections.InfluxDBConfig
}
type nativeSettings struct {
	TLSFault, TLSFluxFault nativeCase
	CreateDenied           nativeCase
	UnrelatedCA            string
	Cases                  []nativeCase
	Fault                  nativeCase
	FluxFault              nativeCase
	Evidence               string
}

func native(t *testing.T) nativeSettings {
	t.Helper()
	if os.Getenv("NYADB_INFLUXDB_IT") != "1" {
		t.Skip("requires owned native InfluxDB fixture")
	}
	raw, err := os.ReadFile(os.Getenv("NYADB_INFLUXDB_FIXTURE"))
	if err != nil {
		t.Fatal("fixture unavailable")
	}
	var cfg nativeSettings
	if json.Unmarshal(raw, &cfg) != nil || len(cfg.Cases) != 6 || cfg.Evidence == "" {
		t.Fatal("invalid fixture")
	}
	return cfg
}
func evidence(t *testing.T, root, name string, value any) {
	t.Helper()
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if os.WriteFile(filepath.Join(root, name+".json"), raw, 0600) != nil {
		t.Fatal("cannot store native evidence")
	}
}
func openNative(t *testing.T, cfg nativeCase) *Client {
	t.Helper()
	c, _, err := Open(context.Background(), cfg.Config, cfg.Secret)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}
func TestNativeInfluxQLExactSeriesAndPartialErrors(t *testing.T) {
	fixture := native(t)
	for _, cfg := range fixture.Cases {
		t.Run(cfg.Name, func(t *testing.T) {
			c := openNative(t, cfg)
			query := `SELECT * FROM "cpu" ORDER BY time`
			result, receipt, err := c.InfluxQL(context.Background(), cfg.Database, query)
			if err != nil || !receipt.ResponseComplete || len(result.Statements) != 1 || len(result.Statements[0].Series) != 1 {
				t.Fatal("native query shape", err)
			}
			series := result.Statements[0].Series[0]
			index := slices.Index(series.Columns, "integer")
			if index < 0 || len(series.Values) != 2 || string(series.Values[0][index]) != "9007199254740993" || string(series.Values[1][index]) != "9223372036854775807" {
				t.Fatal("native integers changed")
			}
			evidence(t, fixture.Evidence, cfg.Name+"-query", struct {
				Result  InfluxQLResult
				Receipt Receipt
			}{result, receipt})
			retentionQuery := "SHOW RETENTION POLICIES ON " + quoteIdentifier(cfg.Database)
			retention, retentionReceipt, retentionErr := c.InfluxQL(context.Background(), cfg.Database, retentionQuery)
			if retentionErr != nil || len(retention.Statements) != 1 || len(retention.Statements[0].Series) != 1 || len(retention.Statements[0].Series[0].Values) == 0 {
				t.Fatal("native retention-policy series rejected", retentionErr)
			}
			evidence(t, fixture.Evidence, cfg.Name+"-retention", struct {
				Result  InfluxQLResult
				Receipt Receipt
			}{retention, retentionReceipt})

			grouped, r, err := c.InfluxQL(context.Background(), cfg.Database, `SELECT * FROM "cpu" GROUP BY "site"`)
			if err != nil || len(grouped.Statements[0].Series) != 2 || grouped.Statements[0].Series[0].Tags["site"] == "" {
				t.Fatal("grouped identity lost", err)
			}
			evidence(t, fixture.Evidence, cfg.Name+"-grouped", struct {
				Result  InfluxQLResult
				Receipt Receipt
			}{grouped, r})
			partial, r, err := c.InfluxQL(context.Background(), cfg.Database, `SELECT * FROM "cpu"; SELECT * FROM "cpu" WHERE missing()`)
			var failed *QueryError
			if !errors.As(err, &failed) || failed.Failures != 1 || len(partial.Statements) != 2 || len(partial.Statements[0].Series[0].Values) != 2 || partial.Statements[1].Error == "" || !c.Alive() {
				t.Fatal("partial errors or successful data lost", err)
			}
			evidence(t, fixture.Evidence, cfg.Name+"-partial", struct {
				Result  InfluxQLResult
				Receipt Receipt
			}{partial, r})
			if cfg.Config.Version == 2 {
				missing, r, e := c.InfluxQL(context.Background(), "unmapped152", `SELECT * FROM "cpu"`)
				if !errors.As(e, &failed) || r.Status != 200 || missing.Statements[0].Error == "" {
					t.Fatal("DBRP failure hidden", e)
				}
				evidence(t, fixture.Evidence, cfg.Name+"-unmapped", struct {
					Result  InfluxQLResult
					Receipt Receipt
				}{missing, r})
			}
			dbs, receipts, err := c.Databases(context.Background())
			if err != nil || len(dbs) == 0 {
				t.Fatal("native metadata", err)
			}
			if cfg.Config.Version == 2 && (len(dbs) < 103 || len(receipts) != 2) {
				t.Fatal("native bucket pagination lost", len(dbs), len(receipts))
			}
			names, r, err := c.Measurements(context.Background(), cfg.Config.Database)
			if err != nil || !slices.Contains(names, "cpu") {
				t.Fatal("native measurements", err)
			}
			evidence(t, fixture.Evidence, cfg.Name+"-metadata", struct {
				Databases        []Database
				DatabaseReceipts []Receipt
				Measurements     []string
				Receipt          Receipt
			}{dbs, receipts, names, r})
			columns, columnReceipts, e := c.Columns(context.Background(), cfg.Config.Database, "cpu")
			if e != nil || len(columnReceipts) != 2 {
				t.Fatal("native field metadata", e)
			}
			roles := map[string]string{}
			for _, col := range columns {
				roles[col.Name] = col.Role
			}
			if roles["site"] != "tag" || roles["integer"] != "field" || roles["note"] != "field" {
				t.Fatal("tag/field roles lost")
			}
			evidence(t, fixture.Evidence, cfg.Name+"-columns", struct {
				Columns  []Column
				Receipts []Receipt
			}{columns, columnReceipts})
			if cfg.Config.Version == 1 {
				mixed, receipts, e := c.Columns(context.Background(), cfg.Config.Database, "mixed152")
				if e != nil {
					t.Fatal(e)
				}
				found := false
				for _, col := range mixed {
					if col.Name == "value" {
						found = slices.Contains(col.Types, "integer") && slices.Contains(col.Types, "string")
					}
				}
				if !found {
					t.Fatal("native cross-shard field types lost")
				}
				evidence(t, fixture.Evidence, cfg.Name+"-mixed-columns", struct {
					Columns  []Column
					Receipts []Receipt
				}{mixed, receipts})
			}

			if cfg.Config.Auth != "none" {
				bad, receipts, e := Open(context.Background(), cfg.Config, "wrong-native-credential152")
				var httpError *HTTPError
				if bad != nil || !errors.As(e, &httpError) || httpError.Status != 401 || len(receipts) == 0 {
					t.Fatal("bad credential accepted", e)
				}
			}
			// Transport owns its original certificate bytes, not the later file contents.
			if cfg.Config.CAFile != "" {
				ca, e := os.ReadFile(cfg.Config.CAFile)
				if e != nil {
					t.Fatal(e)
				}
				path := filepath.Join(t.TempDir(), "captured-ca.pem")
				if os.WriteFile(path, ca, 0600) != nil {
					t.Fatal("CA copy")
				}
				cfg.Config.CAFile = path
				captured := openNative(t, cfg)
				if os.Remove(path) != nil {
					t.Fatal("CA removal")
				}
				if _, _, e := captured.InfluxQL(context.Background(), cfg.Database, query); e != nil {
					t.Fatal("CA was not captured", e)
				}
			}
		})
	}
}

func TestNativeFluxTablesTypesAndMetadata(t *testing.T) {
	fixture := native(t)
	for _, cfg := range fixture.Cases {
		if cfg.Config.Version != 2 {
			continue
		}
		t.Run(cfg.Name, func(t *testing.T) {
			c := openNative(t, cfg)
			query := `from(bucket:"original152") |> range(start:0) |> filter(fn:(r)=>r._measurement == "cpu")`
			result, r, err := c.Flux(context.Background(), query)
			if err != nil || len(result.Tables) < 2 {
				t.Fatal("Flux tables", err)
			}
			values := map[string]bool{}
			types := map[string]bool{}
			count := 0
			for _, table := range result.Tables {
				index := slices.Index(table.Columns, "_value")
				if index < 0 {
					t.Fatal("Flux value column")
				}
				for _, row := range table.Rows {
					values[row[index].Value] = true
					types[table.Types[index]] = true
					count++
				}
			}
			if count != 12 || !values["9007199254740993"] || !values["9223372036854775807"] || !values["18446744073709551615"] || !values["original 中文"] || !types["long"] || !types["unsignedLong"] || !types["boolean"] || !types["double"] || !types["string"] {
				t.Fatal("Flux typed values or table boundaries changed", count, types)
			}
			evidence(t, fixture.Evidence, cfg.Name+"-flux", struct {
				Result  FluxResult
				Receipt Receipt
			}{result, r})
			empty, r, e := c.Flux(context.Background(), `from(bucket:"original152") |> range(start:0) |> filter(fn:(r)=>r._measurement == "absent152")`)
			if e != nil || len(empty.Tables) != 0 {
				t.Fatal("Flux empty result", e)
			}
			evidence(t, fixture.Evidence, cfg.Name+"-empty", struct {
				Result  FluxResult
				Receipt Receipt
			}{empty, r})
			_, r, e = c.Flux(context.Background(), `from(bucket:"original152") |> nativeMissing152()`)
			var httpError *HTTPError
			if !errors.As(e, &httpError) || r.Status != 400 || !r.ResponseComplete {
				t.Fatal("Flux compiler error hidden", e)
			}
			evidence(t, fixture.Evidence, cfg.Name+"-flux-error", r)
		})
	}
}

func TestNativeInfluxOriginalMutationLossCancellationAndClose(t *testing.T) {
	fixture := native(t)
	for _, mode := range []string{"loss", "cancel", "close", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			cfg := fixture.Fault
			if mode == "timeout" {
				cfg.Config.RequestTimeoutSeconds = 1
			}
			c := openNative(t, cfg)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type completed struct {
				receipt Receipt
				err     error
			}
			done := make(chan completed, 1)
			go func() { _, r, e := c.InfluxQL(ctx, "", `CREATE DATABASE "fault152_`+mode+`"`); done <- completed{r, e} }()
			deadline := time.Now().Add(15 * time.Second)
			for {
				if _, err := os.Stat(filepath.Join(fixture.Evidence, "forward-"+mode+".json")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("native mutation not acknowledged")
				}
				time.Sleep(5 * time.Millisecond)
			}
			if mode == "cancel" || mode == "close" {
				_, r, e := c.InfluxQL(context.Background(), cfg.Database, `SHOW MEASUREMENTS`)
				if !errors.Is(e, ErrBusy) || r.Submitted {
					t.Fatal("concurrent original operation accepted", e)
				}
			}
			switch mode {
			case "cancel":
				cancel()
			case "close":
				c.Close()
			}
			var result completed
			select {
			case result = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("original reader did not finish")
			}
			if !errors.Is(result.err, ErrRetired) || !result.receipt.Submitted || result.receipt.ResponseComplete || c.Alive() {
				t.Fatal("uncertain mutation was not retired", result.err)
			}
			_, r, e := c.InfluxQL(context.Background(), cfg.Database, `SHOW MEASUREMENTS`)
			if !errors.Is(e, ErrRetired) || r.Submitted {
				t.Fatal("retired client replayed", e)
			}
			evidence(t, fixture.Evidence, "original-"+mode, result.receipt)
		})
	}
}

func TestNativeInfluxResponseAndRequestBounds(t *testing.T) {
	fixture := native(t)
	cfg := fixture.Cases[0]
	c := openNative(t, cfg)
	_, r, e := c.InfluxQL(context.Background(), cfg.Database, strings.Repeat("x", RequestLimit+1))
	if e == nil || r.Submitted {
		t.Fatal("oversize request submitted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, r, e = c.InfluxQL(ctx, cfg.Database, `SHOW MEASUREMENTS`)
	if !errors.Is(e, context.Canceled) || r.Submitted || !c.Alive() {
		t.Fatal("pre-cancel submitted", e)
	}
	_, r, e = c.InfluxQL(context.Background(), cfg.Database, `SELECT * FROM "bounds152"`)
	if !errors.Is(e, ErrRetired) || !errors.Is(e, ErrBounds) || len(r.Body) != ResponseLimit || r.ResponseComplete || c.Alive() {
		t.Fatal("native response bound", e, len(r.Body))
	}
	evidence(t, fixture.Evidence, "bounds", struct {
		Submitted, Complete bool
		Size                int
	}{r.Submitted, r.ResponseComplete, len(r.Body)})
	clone := r.Clone()
	clone.Body[0] ^= 1
	if bytes.Equal(clone.Body, r.Body) {
		t.Fatal("receipt aliases original")
	}
}
