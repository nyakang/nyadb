package influxdb

import (
	"context"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// Use a private child of the real home directory; never replace HOME or touch
// an existing user certificate. Public cert bytes are removed by test cleanup.
func nativeTLSHome(t *testing.T) (string, string) {
	t.Helper()
	home, ok := os.LookupEnv("HOME")
	if !ok || home == "" {
		t.Fatal("native Linux acceptance requires an existing HOME")
	}
	dir, err := os.MkdirTemp(home, ".nyadb-influx-tls160-")
	if err != nil {
		t.Fatal("cannot create owned certificate directory")
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error("cannot remove owned certificate directory")
		}
	})
	rel, err := filepath.Rel(home, dir)
	if err != nil {
		t.Fatal(err)
	}
	return dir, filepath.ToSlash(rel)
}
func nativeTLSCert(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("native CA unavailable")
	}
	return raw
}
func nativeTLSWrite(t *testing.T, path string, raw []byte) {
	t.Helper()
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal("cannot write owned certificate")
	}
}
func nativeTLSQuery(t *testing.T, s *Session, document uint64, cfg nativeCase, language string) contract.SQLResult {
	t.Helper()
	lease, err := s.ReserveQuery(document)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	db, query := cfg.Database, `SELECT * FROM "cpu" ORDER BY time`
	if language == Flux {
		db = cfg.Config.Database
		query = nativeFlux153
	}
	result, err := lease.Execute(context.Background(), db, query)
	if err != nil || len(result.Sets) == 0 || result.NativeJSON == "" {
		t.Fatal("original TLS native query failed", err)
	}
	return result
}

func TestNativeInfluxTLSCertificateAliasesAndFormats(t *testing.T) {
	f := native(t)
	dir, rel := nativeTLSHome(t)
	for _, cfg := range f.Cases {
		if cfg.Config.TLSMode != "verify-full" {
			continue
		}
		raw := nativeTLSCert(t, cfg.Config.CAFile)
		block, _ := pem.Decode(raw)
		if block == nil {
			t.Fatal("fixture CA is not PEM")
		}
		languages := []string{InfluxQL}
		if cfg.Config.Version == 2 {
			languages = append(languages, Flux)
		}
		for _, format := range []string{"pem", "der"} {
			path := filepath.Join(dir, format+".crt")
			content := raw
			if format == "der" {
				content = block.Bytes
			}
			nativeTLSWrite(t, path, content)
			aliases := []struct{ name, path string }{{"literal", path}, {"tilde", "~/" + rel + "/" + format + ".crt"}, {"home", "$HOME/" + rel + "/" + format + ".crt"}, {"braced", "${HOME}/" + rel + "/" + format + ".crt"}}
			for _, alias := range append([]struct{ name, path string }{}, aliases...) {
				aliases = append(aliases, struct{ name, path string }{"padded-" + alias.name, " \t\u2003" + alias.path + "\r\n "})
			}
			for _, alias := range aliases {
				for _, language := range languages {
					t.Run(cfg.Name+"-"+language+"-"+format+"-"+alias.name, func(t *testing.T) {
						cfg := cfg
						cfg.Config.CAFile = alias.path
						profile, secret := nativeSavedProfile(t, cfg, language)
						if profile.InfluxDBOptions.CAFile != strings.TrimSpace(alias.path) {
							t.Fatal("saved profile rewrote CA alias")
						}
						opened, err := OpenSession(context.Background(), profile, secret)
						if err != nil {
							t.Fatal(err)
						}
						s := opened.(*Session)
						defer s.Close()
						result := nativeTLSQuery(t, s, 160, cfg, language)
						evidence(t, f.Evidence, "tls160-"+cfg.Name+"-"+language+"-"+format+"-"+alias.name, map[string]any{"target": cfg.Name, "language": language, "format": format, "alias": alias.name, "profile": profile, "reopened": true, "result": result})
					})
				}
			}
		}
	}
}

func TestNativeInfluxTLSRejectsInvalidCAAndIdentity(t *testing.T) {
	f := native(t)
	dir, rel := nativeTLSHome(t)
	unrelated := nativeTLSCert(t, f.UnrelatedCA)
	for _, cfg := range f.Cases {
		if cfg.Config.TLSMode != "verify-full" {
			continue
		}
		original := cfg.Config
		cases := []struct {
			name, path string
			raw        []byte
		}{{"missing", filepath.Join(dir, "missing"), nil}, {"directory", dir, nil}, {"empty", filepath.Join(dir, "empty"), []byte{}}, {"invalid", filepath.Join(dir, "invalid"), []byte("not a certificate")}, {"oversize", filepath.Join(dir, "large"), []byte(strings.Repeat("x", (1<<20)+1))}, {"untrusted", filepath.Join(dir, "untrusted"), unrelated}, {"unknown-variable", "${NYADB_INFLUX_UNKNOWN160}/" + rel, nil}, {"named-home", "~nyadb-nonexistent160/" + rel, nil}}
		for _, c := range cases {
			t.Run(cfg.Name+"-"+c.name, func(t *testing.T) {
				if c.raw != nil {
					nativeTLSWrite(t, c.path, c.raw)
				}
				bad := original
				bad.CAFile = c.path
				if client, _, err := Open(context.Background(), bad, cfg.Secret); err == nil {
					client.Close()
					t.Fatal("invalid CA accepted")
				}
			})
		}
		bad := original
		bad.ServerName = "wrong.influx.native"
		if client, _, err := Open(context.Background(), bad, cfg.Secret); err == nil {
			client.Close()
			t.Fatal("wrong certificate identity accepted")
		}
		// Rejection must leave the owned native server usable with its original CA.
		s, err := OpenScopedSession(context.Background(), 160, original, cfg.Secret, InfluxQL)
		if err != nil {
			t.Fatal(err)
		}
		result := nativeTLSQuery(t, s, 161, cfg, InfluxQL)
		s.Close()
		evidence(t, f.Evidence, "tls160-"+cfg.Name+"-rejections", map[string]any{"rejected": 9, "result": result})
	}
}

func TestNativeInfluxTLSOriginalCertificateAndUnknownRecovery(t *testing.T) {
	f := native(t)
	dir, rel := nativeTLSHome(t)
	ctx := context.Background()
	for _, cfg := range []nativeCase{f.TLSFault, f.TLSFluxFault} {
		t.Run(cfg.Name, func(t *testing.T) {
			language := InfluxQL
			db := cfg.Database
			query := `CREATE DATABASE "tls160_unknown"`
			if cfg.Config.Version == 2 {
				language = Flux
				db = cfg.Config.Database
				query = nativeFlux153 + ` |> set(key:"_measurement", value:"tls160_unknown_flux") |> to(bucket:"original152", org:"original org152")`
			}
			raw := nativeTLSCert(t, cfg.Config.CAFile)
			path := filepath.Join(dir, cfg.Name+".pem")
			nativeTLSWrite(t, path, raw)
			cfg.Config.CAFile = "${HOME}/" + rel + "/" + cfg.Name + ".pem"
			original, err := OpenScopedSession(ctx, 160, cfg.Config, cfg.Secret, language)
			if err != nil {
				t.Fatal(err)
			}
			defer original.Close()
			lease, err := original.ReserveQuery(162)
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Release()
			result, err := lease.Execute(ctx, db, query)
			if !errors.Is(err, contract.ErrSQLSessionLost) || result.Recovery == nil {
				t.Fatal("native TLS lost write has no original receipt", err)
			}
			// A changed CA bundle still trusts the same server, but cannot inherit the
			// original write's recovery identity, even with the same profile and path.
			changed := append(append([]byte{}, raw...), nativeTLSCert(t, f.UnrelatedCA)...)
			nativeTLSWrite(t, path, changed)
			other, err := OpenScopedSession(ctx, 160, cfg.Config, cfg.Secret, language)
			if err != nil {
				t.Fatal("changed valid bundle handshake", err)
			}
			alternate, err := other.ReserveQuery(162)
			if err != nil {
				t.Fatal(err)
			}
			if err = alternate.(contract.QueryRecoveryLease).RestoreQueryRecovery(result.Recovery); !errors.Is(err, ErrInvalid) {
				t.Fatal("changed CA inherited unknown write", err)
			}
			alternate.Release()
			other.Close()
			if err = os.Remove(path); err != nil {
				t.Fatal(err)
			}
			replacement, err := lease.Replace()
			if err != nil {
				t.Fatal(err)
			}
			defer replacement.Release()
			readQuery := `SELECT * FROM "cpu" ORDER BY time`
			if language == Flux {
				readQuery = nativeFlux153
			}
			read, err := replacement.Execute(ctx, db, readQuery)
			if err != nil || read.Recovery == nil {
				t.Fatal("original lease reread removed CA", err)
			}
			if _, err = OpenScopedSession(ctx, 160, cfg.Config, cfg.Secret, language); !errors.Is(err, ErrTLS) {
				t.Fatal("new session ignored removed CA", err)
			}
			nativeTLSWrite(t, path, raw)
			restored, err := OpenScopedSession(ctx, 160, cfg.Config, cfg.Secret, language)
			if err != nil {
				t.Fatal(err)
			}
			defer restored.Close()
			next, err := restored.ReserveQuery(162)
			if err != nil {
				t.Fatal(err)
			}
			defer next.Release()
			if err = next.(contract.QueryRecoveryLease).RestoreQueryRecovery(result.Recovery); err != nil {
				t.Fatal("original CA recovery failed", err)
			}
			blocked, err := next.Execute(ctx, db, query)
			if !errors.Is(err, contract.ErrQueryWriteUnknown) || sessionReceipt(t, blocked).Current.Submitted {
				t.Fatal("TLS recovery replayed write", err)
			}
			later, err := next.Execute(ctx, db, readQuery)
			if err != nil || later.Recovery == nil {
				t.Fatal("later read replaced unknown receipt", err)
			}
			evidence(t, f.Evidence, "tls160-"+cfg.Name+"-recovery", map[string]any{"original": result, "captured_read": read, "later_read": later, "blocked": blocked, "changed_bundle_rejected": true, "removed_file_original_lease_preserved": true})
		})
	}
}

// The fixture runs this in a separate process with SSL_CERT_FILE pointing at
// its owned native CA. No system certificate store is edited.
func TestNativeInfluxTLSAdditionalCAKeepsDefaultRoots(t *testing.T) {
	f := native(t)
	if os.Getenv("NYADB_INFLUX_TLS_SYSTEM_ROOT_IT") != "1" {
		t.Skip("requires isolated native system-root process")
	}
	for _, cfg := range f.Cases {
		if cfg.Config.TLSMode != "verify-full" {
			continue
		}
		languages := []string{InfluxQL}
		if cfg.Config.Version == 2 {
			languages = append(languages, Flux)
		}
		for _, language := range languages {
			for _, name := range []string{"default", "additional", "blank"} {
				custom := name == "additional"
				cfg := cfg
				cfg.Config.CAFile = ""
				if custom {
					cfg.Config.CAFile = f.UnrelatedCA
				}
				if name == "blank" {
					cfg.Config.CAFile = " \t\u2003\r\n "
				}
				t.Run(cfg.Name+"-"+language+"-"+name, func(t *testing.T) {
					s, err := OpenScopedSession(context.Background(), 160, cfg.Config, cfg.Secret, language)
					if err != nil {
						t.Fatal("default roots were replaced", err)
					}
					defer s.Close()
					result := nativeTLSQuery(t, s, 163, cfg, language)
					evidence(t, f.Evidence, "tls160-"+cfg.Name+"-"+language+"-"+name+"-roots", map[string]any{"result": result, "custom": custom, "native_default_root_retained": true})
				})
			}
		}
	}
}
