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

type influxPublic159Case struct {
	Name, Secret, Database string
	Config                 connections.InfluxDBConfig
}
type influxPublic159Fixture struct {
	Cases            []influxPublic159Case
	Fault, FluxFault influxPublic159Case
	Evidence         string
}

func influxPublic159Native(t *testing.T) influxPublic159Fixture {
	t.Helper()
	if os.Getenv("NYADB_INFLUXDB_IT") != "1" {
		t.Skip("owned native InfluxDB fixture required")
	}
	raw, err := os.ReadFile(os.Getenv("NYADB_INFLUXDB_FIXTURE"))
	if err != nil {
		t.Fatal("owned fixture unavailable")
	}
	var f influxPublic159Fixture
	if json.Unmarshal(raw, &f) != nil || len(f.Cases) != 6 || f.Evidence == "" {
		t.Fatal("invalid owned fixture")
	}
	return f
}
func influxPublic159URI(t *testing.T, cfg influxPublic159Case, language string) string {
	t.Helper()
	u, err := url.Parse(cfg.Config.Endpoint)
	if err != nil {
		t.Fatal("invalid owned endpoint")
	}
	u.Scheme, u.Path = "influxdb", cfg.Config.APIPath
	v, err := url.ParseQuery(cfg.Config.URLParams)
	if err != nil {
		t.Fatal("invalid owned parameters")
	}
	v.Set("language", language)
	v.Set("sslmode", cfg.Config.TLSMode)
	if cfg.Config.CAFile != "" {
		v.Set("ca_file", cfg.Config.CAFile)
	}
	if cfg.Config.ServerName != "" {
		v.Set("server_name", cfg.Config.ServerName)
	}
	if cfg.Config.Version == 2 {
		v.Set("version", "2")
		v.Set("org", cfg.Config.Organization)
		v.Set("token", cfg.Secret)
		if language == "flux" {
			v.Set("bucket", cfg.Config.Database)
		} else {
			v.Set("db", cfg.Database)
		}
	} else {
		v.Set("db", cfg.Database)
		if cfg.Config.Auth == "basic" {
			u.User = url.UserPassword(cfg.Config.Username, cfg.Secret)
		}
	}
	u.RawQuery = v.Encode()
	return u.String()
}

func TestInfluxDBNativeBuiltinModesAndOriginalGeneration(t *testing.T) {
	f := influxPublic159Native(t)
	for _, cfg := range append(append([]influxPublic159Case{}, f.Cases...), f.FluxFault) {
		languages := []string{"influxql"}
		if cfg.Config.Version == 2 {
			languages = append(languages, "flux")
		}
		for _, language := range languages {
			t.Run(cfg.Name+"-"+language, func(t *testing.T) {
				ctx := context.Background()
				parsed, err := connections.ParseURI(influxPublic159URI(t, cfg, language))
				if err != nil {
					t.Fatal(err)
				}
				p := parsed.Profile
				p.ID = 159
				m := New()
				RegisterBuiltins(m, nil)
				defer m.Close()
				if err = m.Test(ctx, p, parsed.Password); err != nil || m.IsConnected(p.ID) {
					t.Fatal("probe published or failed", err)
				}
				if cfg.Secret != "" {
					if err = m.Test(ctx, p, "wrong-native-token"); err == nil {
						t.Fatal("bad credential accepted")
					}
				}
				session, err := m.ConnectSession(ctx, p, parsed.Password)
				if err != nil {
					t.Fatal(err)
				}
				n := contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database}
				if m.Namespace(p.ID, "") != n {
					t.Fatal("catalog/schema changed")
				}
				q, err := contract.Require[contract.QueryProvider](session)
				if err != nil {
					t.Fatal(err)
				}
				lease, err := q.ReserveQuery(159)
				if err != nil {
					t.Fatal(err)
				}
				defer lease.Release()
				if lease.(contract.QueryLanguageLease).QueryLanguage() != language {
					t.Fatal("public lease lost captured language")
				}
				source := `SELECT * FROM "cpu" ORDER BY time`
				if language == "flux" {
					source = `from(bucket:"original152") |> range(start:0) |> filter(fn:(r)=>r._measurement=="cpu")`
				}
				result, err := lease.Execute(ctx, p.Database, source)
				if err != nil || result.NativeJSON == "" || len(result.Sets) == 0 {
					t.Fatal("public native query", err)
				}
				meta, err := contract.Require[contract.MetadataProvider](session)
				if err != nil {
					t.Fatal(err)
				}
				objects, err := meta.Browse(ctx, n)
				if err != nil || len(objects) == 0 {
					t.Fatal("public native browse", err)
				}
				object := n.Object("table", "cpu")
				found := false
				for _, o := range objects {
					if o.Ref == object {
						found = true
					}
				}
				if !found {
					t.Fatal("original cpu missing")
				}
				structure, err := meta.TableMetadata(ctx, object)
				if err != nil || len(structure.Columns) == 0 {
					t.Fatal("structure", err)
				}
				data, err := contract.ComposeData(session).ReserveDocument(object)
				var page *contract.DataPage
				if language == "flux" {
					if !errors.Is(err, contract.ErrUnsupported) {
						t.Fatal("Flux borrowed InfluxQL data", err)
					}
				} else {
					if err != nil {
						t.Fatal(err)
					}
					defer data.Close()
					page, err = data.Runtime().AdvancedLoader(ctx, p.ID, p.Database, "cpu", contract.DataOptions{Object: object, Limit: 20})
					if err != nil || len(page.Rows) == 0 {
						t.Fatal("public grid", err)
					}
				}
				generation := session.Generation()
				if err = m.Disconnect(p.ID); err != nil {
					t.Fatal(err)
				}
				next, err := m.ConnectSession(ctx, p, parsed.Password)
				if err != nil || next.Generation() <= generation {
					t.Fatal("public generation", err)
				}
				if _, err = lease.Execute(ctx, p.Database, source); !errors.Is(err, contract.ErrRevoked) {
					t.Fatal("old query lease retargeted", err)
				}
				if data != nil {
					if _, err = data.Runtime().AdvancedLoader(ctx, p.ID, p.Database, "cpu", contract.DataOptions{Object: object, Limit: 20}); !errors.Is(err, contract.ErrRevoked) {
						t.Fatal("old grid retargeted", err)
					}
				}
				raw, _ := json.Marshal(map[string]any{"profile": p, "namespace": n, "result": result, "page": page, "structure": structure, "generation_advanced": true, "original_lease_revoked": true, "probe_did_not_publish": true})
				if cfg.Secret != "" && strings.Contains(string(raw), cfg.Secret) {
					t.Fatal("credential leaked")
				}
				if err = os.WriteFile(filepath.Join(f.Evidence, "public159-runtime-"+cfg.Name+"-"+language+".json"), raw, 0600); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}
