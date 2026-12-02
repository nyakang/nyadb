package influxdb

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func sessionNative(t *testing.T, cfg nativeCase, id int64, language string) *Session {
	t.Helper()
	if language == InfluxQL {
		cfg.Config.Database = cfg.Database
	}
	s, e := OpenScopedSession(context.Background(), id, cfg.Config, cfg.Secret, language)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func sessionReceipt(t *testing.T, r contract.SQLResult) queryReceipt {
	t.Helper()
	var value queryReceipt
	if json.Unmarshal([]byte(r.NativeJSON), &value) != nil {
		t.Fatal("missing original session receipt")
	}
	return value
}

const nativeFlux153 = `from(bucket:"original152") |> range(start:0) |> filter(fn:(r)=>r._measurement == "cpu")`

func TestNativeInfluxSessionNamespacesProjectionAndFiles(t *testing.T) {
	fixture := native(t)
	ctx := context.Background()
	for _, cfg := range fixture.Cases {
		languages := []string{InfluxQL}
		if cfg.Config.Version == 2 {
			languages = append(languages, Flux)
		}
		for _, language := range languages {
			t.Run(cfg.Name+"-"+language, func(t *testing.T) {
				s := sessionNative(t, cfg, 153, language)
				catalog := cfg.Database
				if language == Flux {
					catalog = cfg.Config.Database
				}
				n := s.Namespace(catalog)
				if n.ProfileID != 153 || n.Catalog != catalog || n.Schema != "" {
					t.Fatal("native namespace changed")
				}
				namespaces, e := s.Namespaces(ctx)
				if e != nil {
					t.Fatal(e)
				}
				found := false
				for _, item := range namespaces {
					found = found || item.Ref == n
				}
				if !found {
					t.Fatal("query language target missing")
				}
				objects, e := s.Browse(ctx, n)
				if e != nil {
					t.Fatal(e)
				}
				found = false
				for _, o := range objects {
					found = found || o.Ref == n.Object("table", "cpu")
				}
				if !found {
					t.Fatal("qualified measurement missing")
				}
				structure, e := s.TableMetadata(ctx, n.Object("table", "cpu"))
				if e != nil || len(structure.Columns) < 7 || structure.Editable {
					t.Fatal("native structure", e)
				}
				for _, col := range structure.Columns {
					if col.Key != "" || col.Position < 1 {
						t.Fatal("invented identity or missing ordinal")
					}
				}
				wrong := n
				wrong.ProfileID++
				if _, e = s.Browse(ctx, wrong); !errors.Is(e, ErrInvalid) {
					t.Fatal("foreign profile metadata accepted")
				}
				wrong = n
				wrong.Schema = "iox"
				if _, e = s.Browse(ctx, wrong); !errors.Is(e, ErrInvalid) {
					t.Fatal("InfluxDB3 schema accepted")
				}
				globalConfig := cfg
				globalConfig.Database = ""
				globalConfig.Config.Database = ""
				global := sessionNative(t, globalConfig, 153, language)
				globalLease, e := global.ReserveQuery(99)
				if e != nil {
					t.Fatal(e)
				}
				defer globalLease.Release()
				globalQuery := "SHOW DATABASES"
				if language == Flux {
					globalQuery = nativeFlux153
				}
				globalResult, e := globalLease.Execute(ctx, "", globalQuery)
				if e != nil || sessionReceipt(t, globalResult).Namespace != (contract.NamespaceRef{ProfileID: 153}) {
					t.Fatal("connection-level query rejected or retargeted", e)
				}
				if _, e = global.Browse(ctx, global.Namespace("")); !errors.Is(e, ErrInvalid) {
					t.Fatal("object browsing invented a default database")
				}
				evidence(t, fixture.Evidence, cfg.Name+"-session-global-"+language, globalResult)

				lease, e := s.ReserveQuery(1)
				if e != nil {
					t.Fatal(e)
				}
				defer lease.Release()
				if _, e = s.ReserveQuery(1); !errors.Is(e, ErrInvalid) {
					t.Fatal("duplicate document accepted")
				}
				if e = lease.Preconnect(ctx); e != nil {
					t.Fatal(e)
				}
				query := `SELECT * FROM "cpu" ORDER BY time`
				if language == Flux {
					query = nativeFlux153
				}
				streamed := 0
				result, e := lease.ExecuteStream(ctx, catalog, query, func(_ int, _ []contract.Column, row []contract.Cell) error {
					if row != nil {
						streamed++
					}
					return nil
				})
				if e != nil || len(result.Sets) < 2 || streamed == 0 {
					t.Fatal("native projection", e)
				}
				receipt := sessionReceipt(t, result)
				if receipt.Namespace != n || receipt.Document != 1 || receipt.Language != language || !receipt.Current.ResponseComplete {
					t.Fatal("original receipt retargeted")
				}
				if language == Flux && (receipt.Analysis == nil || receipt.Analysis.Status != 200) {
					t.Fatal("native AST not retained")
				}
				exact := false
				for _, set := range result.Sets[:len(result.Sets)-1] {
					for _, row := range set.Rows {
						for _, cell := range row {
							if cell.Kind == contract.Integer && cell.Text == "9007199254740993" {
								exact = true
							}
						}
					}
				}
				if !exact {
					t.Fatal("exact integer lost")
				}
				evidence(t, fixture.Evidence, cfg.Name+"-session-"+language, struct {
					Namespaces []contract.Namespace
					Objects    []contract.DBObject
					Structure  *contract.TableStructure
					Result     contract.SQLResult
				}{namespaces, objects, structure, result})
				emptyQuery := `SELECT * FROM "cpu" WHERE site = 'absent153'`
				if language == Flux {
					emptyQuery = `from(bucket:"original152") |> range(start:0) |> filter(fn:(r)=>r._measurement == "absent153")`
				}
				empty, e := lease.Execute(ctx, catalog, emptyQuery)
				if e != nil || len(empty.Sets) != 2 || len(empty.Sets[0].Rows) != 0 || len(empty.Sets[0].Columns) != 0 {
					t.Fatal("empty query invented data rows", e)
				}
				evidence(t, fixture.Evidence, cfg.Name+"-session-empty-"+language, empty)

				file, e := lease.(contract.QueryFileLease).ExecuteFile(ctx, catalog, strings.NewReader(query))
				if e != nil || file.Steps[0].SQL != query || sessionReceipt(t, file).Namespace != n {
					t.Fatal("original query file lost", e)
				}
				if _, e = lease.(contract.QueryFileLease).ExecuteFile(ctx, catalog, strings.NewReader(strings.Repeat("x", RequestLimit+1))); !errors.Is(e, ErrBounds) {
					t.Fatal("file bound ignored", e)
				}
				if language == InfluxQL {
					partial, e := lease.Execute(ctx, catalog, `SELECT * FROM "cpu"; SELECT * FROM "cpu" WHERE missing()`)
					var business *QueryError
					if !errors.As(e, &business) || partial.Recovery != nil || len(partial.Steps) != 2 || partial.Steps[0].State != "completed" || partial.Steps[1].State != "failed" || len(partial.Sets) < 2 || len(partial.Sets[0].Rows) != 2 {
						t.Fatal("partial outcomes lost", e)
					}
					evidence(t, fixture.Evidence, cfg.Name+"-session-partial", partial)
				} else {
					pure, _, e := lease.(*queryLease).client.fluxReadOnly(ctx, nativeFlux153)
					if e != nil || !pure {
						t.Fatal("native read classification", e)
					}
					write, _, e := lease.(*queryLease).client.fluxReadOnly(ctx, nativeFlux153+` |> to(bucket:"original152")`)
					if e != nil || write {
						t.Fatal("native write classified as read", e)
					}
					shadow, _, e := lease.(*queryLease).client.fluxReadOnly(ctx, `from = (bucket) => to(bucket:bucket)`+"\n"+`from(bucket:"original152")`)
					if e != nil || shadow {
						t.Fatal("shadowed builtin classified as read", e)
					}
				}
				next, e := lease.Replace()
				if e != nil {
					t.Fatal(e)
				}
				defer next.Release()
				if _, e = lease.Execute(ctx, catalog, query); !errors.Is(e, contract.ErrRevoked) {
					t.Fatal("replaced original executed", e)
				}
				if e = next.Preconnect(ctx); e != nil {
					t.Fatal(e)
				}
				if e = s.Close(); e != nil {
					t.Fatal(e)
				}
				if e = next.(contract.QueryLeaseStatus).CheckQueryLease(); !errors.Is(e, contract.ErrRevoked) {
					t.Fatal("session close retained lease", e)
				}
			})
		}
	}
}

func awaitNative153(t *testing.T, root, mode string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if _, e := os.Stat(filepath.Join(root, "forward-session-"+mode+".json")); e == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("native operation acknowledgement missing", mode)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestNativeInfluxSessionUncertaintySurvivesReplacementAndDisconnect(t *testing.T) {
	fixture := native(t)
	ctx := context.Background()
	for _, mode := range []string{"loss", "cancel", "release", "replace", "disconnect", "read-loss"} {
		t.Run(mode, func(t *testing.T) {
			cfg := fixture.Fault
			namespace := "original152"
			if mode == "loss" {
				cfg.Database = ""
				cfg.Config.Database = ""
				namespace = ""
			}
			s := sessionNative(t, cfg, 153, InfluxQL)
			lease, e := s.ReserveQuery(20)
			if e != nil {
				t.Fatal(e)
			}
			defer lease.Release()
			if e = lease.Preconnect(ctx); e != nil {
				t.Fatal(e)
			}
			query := `CREATE DATABASE "fault153_` + mode + `"`
			if mode == "read-loss" {
				query = `SELECT * FROM "cpu" WHERE site = 'fault153_read_loss'`
			}
			child, cancel := context.WithCancel(ctx)
			defer cancel()
			type complete struct {
				result contract.SQLResult
				err    error
			}
			done := make(chan complete, 1)
			go func() { r, e := lease.Execute(child, namespace, query); done <- complete{r, e} }()
			awaitNative153(t, fixture.Evidence, mode)
			var next contract.QueryLease
			switch mode {
			case "cancel":
				cancel()
			case "release":
				lease.Release()
			case "replace":
				next, e = lease.Replace()
			case "disconnect":
				s.Close()
			}
			if e != nil {
				t.Fatal(e)
			}
			var outcome complete
			select {
			case outcome = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("original executor did not acknowledge")
			}
			if !errors.Is(outcome.err, contract.ErrSQLSessionLost) {
				t.Fatal("original lease not lost", outcome.err)
			}
			if mode == "read-loss" {
				if outcome.result.Recovery != nil || outcome.result.Steps[0].State != "interrupted" {
					t.Fatal("read became uncertain write")
				}
				evidence(t, fixture.Evidence, "session-"+mode, outcome.result)
				return
			}
			if outcome.result.Recovery == nil || outcome.result.Steps[0].State != "uncertain" {
				t.Fatal("uncertainty missing", outcome.err)
			}
			evidence(t, fixture.Evidence, "session-"+mode, outcome.result)
			restored := sessionNative(t, cfg, 153, InfluxQL)
			if next == nil {
				next, e = restored.ReserveQuery(20)
				if e != nil {
					t.Fatal(e)
				}
				if e = next.(contract.QueryRecoveryLease).RestoreQueryRecovery(outcome.result.Recovery); e != nil {
					t.Fatal(e)
				}
			}
			defer next.Release()
			read, e := next.Execute(ctx, "original152", `SELECT * FROM "cpu" ORDER BY time`)
			if e != nil || read.Recovery == nil || len(read.Sets[0].Rows) != 2 {
				t.Fatal("recovery lost original uncertainty or read", e)
			}
			blocked, e := next.Execute(ctx, "original152", `CREATE DATABASE "must_not_replay153"`)
			if !errors.Is(e, contract.ErrQueryWriteUnknown) || blocked.Steps[0].State != "not_started" || sessionReceipt(t, blocked).Current.Submitted {
				t.Fatal("unknown write replayed", e)
			}
			evidence(t, fixture.Evidence, "session-"+mode+"-recovered", read)
			evidence(t, fixture.Evidence, "session-"+mode+"-blocked", blocked)
			foreign := sessionNative(t, cfg, 154, InfluxQL)
			bad, _ := foreign.ReserveQuery(20)
			defer bad.Release()
			if e = bad.(contract.QueryRecoveryLease).RestoreQueryRecovery(outcome.result.Recovery); !errors.Is(e, ErrInvalid) {
				t.Fatal("foreign recovery accepted")
			}
			badDoc, _ := restored.ReserveQuery(21)
			defer badDoc.Release()
			if e = badDoc.(contract.QueryRecoveryLease).RestoreQueryRecovery(outcome.result.Recovery); !errors.Is(e, ErrInvalid) {
				t.Fatal("foreign document recovery accepted")
			}
		})
	}
}

func TestNativeFluxSessionOriginalWriteAndReadRecovery(t *testing.T) {
	fixture := native(t)
	cfg := fixture.FluxFault
	ctx := context.Background()
	s := sessionNative(t, cfg, 153, Flux)
	lease, e := s.ReserveQuery(30)
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Release()
	query := nativeFlux153 + ` |> set(key:"_measurement", value:"fault153_flux_loss") |> to(bucket:"original152", org:"original org152")`
	result, e := lease.Execute(ctx, "original152", query)
	if !errors.Is(e, contract.ErrSQLSessionLost) || result.Recovery == nil || result.Steps[0].State != "uncertain" {
		t.Fatal("native Flux uncertainty", e)
	}
	awaitNative153(t, fixture.Evidence, "flux-loss")
	evidence(t, fixture.Evidence, "session-flux-loss", result)
	next, e := lease.Replace()
	if e != nil {
		t.Fatal(e)
	}
	defer next.Release()
	read, e := next.Execute(ctx, "original152", nativeFlux153)
	if e != nil || read.Recovery == nil || len(read.Sets) < 2 {
		t.Fatal("Flux safe read after uncertainty", e)
	}
	blocked, e := next.Execute(ctx, "original152", query)
	if !errors.Is(e, contract.ErrQueryWriteUnknown) || sessionReceipt(t, blocked).Current.Submitted {
		t.Fatal("Flux write replayed", e)
	}
	evidence(t, fixture.Evidence, "session-flux-recovered", read)
	evidence(t, fixture.Evidence, "session-flux-blocked", blocked)
	s.Close()
	fresh := sessionNative(t, cfg, 153, Flux)
	original, _ := fresh.ReserveQuery(30)
	defer original.Release()
	if e = original.(contract.QueryRecoveryLease).RestoreQueryRecovery(result.Recovery); e != nil {
		t.Fatal("Flux disconnect lost receipt", e)
	}
	if e = original.Preconnect(ctx); e != nil {
		t.Fatal(e)
	}
	wrongMode := sessionNative(t, cfg, 153, InfluxQL)
	foreign, _ := wrongMode.ReserveQuery(30)
	defer foreign.Release()
	if e = foreign.(contract.QueryRecoveryLease).RestoreQueryRecovery(result.Recovery); !errors.Is(e, ErrInvalid) {
		t.Fatal("foreign language recovery accepted")
	}
}

func TestInfluxQLReadProofRejectsMutationAndAmbiguity(t *testing.T) {
	for _, q := range []string{`SELECT * FROM "cpu"`, "-- comment\nSHOW DATABASES; SELECT 'INTO' FROM cpu", `SELECT "into" FROM cpu WHERE site = 'x; DROP DATABASE y'`} {
		if !influxQLReadOnly(q) {
			t.Fatal("safe read not recognized")
		}
	}
	for _, q := range []string{`SELECT * INTO "copy" FROM cpu`, `SELECT * FROM cpu; CREATE DATABASE x`, `SELECT /.+/ FROM cpu`, `from(bucket:"x") |> to(bucket:"y")`, `SELECT 'unterminated`, `/* comment */ DELETE FROM cpu`} {
		if influxQLReadOnly(q) {
			t.Fatal("potential write classified as read")
		}
	}
}
