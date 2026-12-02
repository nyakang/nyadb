package influxdb

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/storage/localdb"
)

func nativeProfileURI(t *testing.T, cfg nativeCase, language string) string {
	t.Helper()
	u, err := url.Parse(cfg.Config.Endpoint)
	if err != nil {
		t.Fatal("invalid owned endpoint")
	}
	u.Scheme, u.Path = "influxdb", cfg.Config.APIPath
	values, err := url.ParseQuery(cfg.Config.URLParams)
	if err != nil {
		t.Fatal("invalid owned query params")
	}
	values.Set("language", language)
	values.Set("sslmode", cfg.Config.TLSMode)
	if cfg.Config.CAFile != "" {
		values.Set("ca_file", cfg.Config.CAFile)
	}
	if cfg.Config.ServerName != "" {
		values.Set("server_name", cfg.Config.ServerName)
	}
	if cfg.Config.Version == 2 {
		values.Set("version", "2")
		values.Set("org", cfg.Config.Organization)
		values.Set("token", cfg.Secret)
		if language == Flux {
			values.Set("bucket", cfg.Config.Database)
		} else {
			values.Set("db", cfg.Database)
		}
	} else {
		values.Set("db", cfg.Database)
		if cfg.Config.Auth == "basic" {
			u.User = url.UserPassword(cfg.Config.Username, cfg.Secret)
		}
	}
	u.RawQuery = values.Encode()
	return u.String()
}

func nativeSavedProfile(t *testing.T, cfg nativeCase, language string) (connections.Profile, string) {
	t.Helper()
	parsed, err := connections.ParseInfluxDBURI(nativeProfileURI(t, cfg, language))
	if err != nil {
		t.Fatal("owned URI rejected", err)
	}
	if parsed.Password != cfg.Secret {
		t.Fatal("URI credential changed")
	}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "profiles.sqlite")
	db, err := localdb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	p, err := localdb.NewProfileStore(db).Create(ctx, parsed.Profile)
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	if err = db.QueryRow("SELECT mysql_advanced_json FROM connection_profiles WHERE id=?", p.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if cfg.Secret != "" && strings.Contains(stored, cfg.Secret) {
		t.Fatal("secret persisted in native options")
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = localdb.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := localdb.NewProfileStore(db).Get(ctx, p.ID)
	if err != nil || got.InfluxDBOptions != p.InfluxDBOptions || got.Database != p.Database || got.Username != p.Username {
		t.Fatal("saved native identity changed on reopen", err)
	}
	return got, parsed.Password
}

func TestNativeInfluxSavedProfileModes(t *testing.T) {
	fixture := native(t)
	cases := append(append([]nativeCase{}, fixture.Cases...), fixture.FluxFault)
	ctx := context.Background()
	for _, cfg := range cases {
		languages := []string{InfluxQL}
		if cfg.Config.Version == 2 {
			languages = append(languages, Flux)
		}
		for _, language := range languages {
			t.Run(cfg.Name+"-"+language, func(t *testing.T) {
				p, secret := nativeSavedProfile(t, cfg, language)
				opened, err := OpenSession(ctx, p, secret)
				if err != nil {
					t.Fatal(err)
				}
				s := opened.(*Session)
				t.Cleanup(func() { s.Close() })
				n := s.Namespace("")
				if n.ProfileID != p.ID || n.Catalog != p.Database || n.Schema != "" || s.language != language {
					t.Fatal("saved mode or namespace changed")
				}
				namespaces, err := s.Namespaces(ctx)
				if err != nil {
					t.Fatal(err)
				}
				found := false
				for _, item := range namespaces {
					found = found || item.Ref == n
				}
				if !found {
					t.Fatal("saved scope absent from native metadata")
				}
				objects, err := s.Browse(ctx, n)
				if err != nil {
					t.Fatal(err)
				}
				found = false
				for _, object := range objects {
					found = found || object.Ref == n.Object("table", "cpu")
				}
				if !found {
					t.Fatal("original measurement absent")
				}
				lease, err := s.ReserveQuery(158)
				if err != nil {
					t.Fatal(err)
				}
				defer lease.Release()
				if err = lease.Preconnect(ctx); err != nil {
					t.Fatal(err)
				}
				query := `SELECT * FROM "cpu" ORDER BY time`
				if language == Flux {
					query = nativeFlux153
				}
				result, err := lease.Execute(ctx, p.Database, query)
				if err != nil {
					t.Fatal(err)
				}
				receipt := sessionReceipt(t, result)
				if receipt.Namespace != n || receipt.Language != language || !receipt.Current.ResponseComplete {
					t.Fatal("saved mode not preserved in original receipt")
				}
				exact := false
				for _, set := range result.Sets {
					for _, row := range set.Rows {
						for _, cell := range row {
							exact = exact || cell.Kind == contract.Integer && cell.Text == "9007199254740993"
						}
					}
				}
				if !exact {
					t.Fatal("saved native query lost exact integers")
				}
				original := p
				p.Database, p.InfluxDBOptions.Language, p.InfluxDBOptions.Organization = "different", "invalid", "different"
				if s.Namespace("") != n || s.language != language {
					t.Fatal("profile edit retargeted captured session")
				}
				if _, err = OpenSession(ctx, p, secret); !errors.Is(err, connections.ErrInvalid) {
					t.Fatal("invalid mode opened")
				}
				if err = s.Close(); err != nil || s.Alive() {
					t.Fatal("saved session close", err)
				}
				if _, err = lease.Execute(ctx, n.Catalog, query); err == nil {
					t.Fatal("closed original lease reused")
				}
				recovered, err := OpenSession(ctx, original, secret)
				if err != nil {
					t.Fatal(err)
				}
				if recovered.(*Session).Namespace("") != n {
					t.Fatal("explicit reopen changed original namespace")
				}
				recovered.Close()
				evidence(t, fixture.Evidence, cfg.Name+"-profile158-"+language, struct {
					Profile                                           connections.Profile
					Namespaces                                        []contract.Namespace
					Objects                                           []contract.DBObject
					Result                                            contract.SQLResult
					Reopened, EditedCopyIsolated, ClosedLeaseRejected bool
				}{original, namespaces, objects, result, true, true, true})
			})
		}
	}
}

func TestNativeInfluxSavedProfileRejectsWrongAuthAndScope(t *testing.T) {
	fixture := native(t)
	cases := append(append([]nativeCase{}, fixture.Cases...), fixture.FluxFault)
	ctx := context.Background()
	for _, cfg := range cases {
		t.Run(cfg.Name, func(t *testing.T) {
			p, secret := nativeSavedProfile(t, cfg, InfluxQL)
			outcomes := map[string]bool{}
			checkDenied := func(name string, candidate connections.Profile, credential string) {
				t.Helper()
				s, err := OpenSession(ctx, candidate, credential)
				if s != nil {
					s.Close()
				}
				if err == nil {
					t.Fatal("invalid native connection accepted", name)
				}
				outcomes[name] = true
			}
			if secret != "" {
				checkDenied("wrong_credential", p, "wrong-original-credential158")
				checkDenied("missing_credential", p, "")
			} else {
				checkDenied("credential_on_anonymous", p, "wrong-original-credential158")
			}
			if p.TLSMode == "verify-full" {
				bad := p
				bad.InfluxDBOptions.ServerName = "wrong.native"
				checkDenied("certificate_identity", bad, secret)
				bad = p
				bad.InfluxDBOptions.CAFile = ""
				checkDenied("untrusted_certificate", bad, secret)
			}
			if cfg.Config.Version == 2 {
				// A missing DBRP database must not transparently become Flux.
				// Native V2 may separately offer a bucket-named virtual DBRP.
				bad := p
				bad.Database = "unmapped_profile158"
				s, err := OpenSession(ctx, bad, secret)
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				lease, err := s.(*Session).ReserveQuery(158)
				if err != nil {
					t.Fatal(err)
				}
				defer lease.Release()
				result, err := lease.Execute(ctx, bad.Database, `SELECT * FROM "cpu"`)
				if err == nil {
					t.Fatal("missing DBRP silently redirected")
				}
				var receipt queryReceipt
				if json.Unmarshal([]byte(result.NativeJSON), &receipt) != nil || receipt.Language != InfluxQL || receipt.Namespace.Catalog != bad.Database {
					t.Fatal("failed DBRP identity lost")
				}
				evidence(t, fixture.Evidence, cfg.Name+"-profile158-no-fallback", result)
				outcomes["no_missing_dbrp_fallback"] = true
				virtual, err := lease.Execute(ctx, cfg.Config.Database, `SELECT * FROM "cpu" ORDER BY time`)
				if err != nil {
					t.Fatal("native virtual DBRP rejected", err)
				}
				if json.Unmarshal([]byte(virtual.NativeJSON), &receipt) != nil || receipt.Language != InfluxQL || receipt.Namespace.Catalog != cfg.Config.Database {
					t.Fatal("virtual DBRP changed query language")
				}
				evidence(t, fixture.Evidence, cfg.Name+"-profile158-native-virtual-dbrp", virtual)
				outcomes["native_virtual_dbrp_preserved"] = true
			}
			evidence(t, fixture.Evidence, cfg.Name+"-profile158-rejections", outcomes)
		})
	}
}
