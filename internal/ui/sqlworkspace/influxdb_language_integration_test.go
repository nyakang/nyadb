package sqlworkspace

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"strconv"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/services/queries"
)

func influx159Profile(t *testing.T, cfg influx154Case, language string) connections.Profile {
	t.Helper()
	u, e := url.Parse(cfg.Config.Endpoint)
	if e != nil {
		t.Fatal(e)
	}
	host, port, e := net.SplitHostPort(u.Host)
	if e != nil {
		t.Fatal(e)
	}
	number, e := strconv.Atoi(port)
	if e != nil {
		t.Fatal(e)
	}
	p, e := connections.Defaults(connections.InfluxDB)
	if e != nil {
		t.Fatal(e)
	}
	p.ID, p.Name, p.Host, p.Port, p.Username, p.TLSMode = 159, "native language", host, uint16(number), cfg.Config.Username, cfg.Config.TLSMode
	p.Database = cfg.Database
	if language == "flux" {
		p.Database = cfg.Config.Database
	}
	p.InfluxDBOptions = connections.InfluxDBOptions{Version: 1, ServerVersion: cfg.Config.Version, Language: language, Auth: cfg.Config.Auth, Organization: cfg.Config.Organization, APIPath: cfg.Config.APIPath, URLParams: cfg.Config.URLParams, CAFile: cfg.Config.CAFile, ServerName: cfg.Config.ServerName, ConnectTimeoutSeconds: 10, RequestTimeoutSeconds: 40}
	return p
}

func TestInfluxDBNativePublicLanguageIdentityAndRestoration(t *testing.T) {
	f := influx154Native(t)
	cfg := f.FluxFault
	for _, language := range []string{"influxql", "flux"} {
		t.Run(language, func(t *testing.T) {
			ctx := context.Background()
			p := influx159Profile(t, cfg, language)
			m := dbruntime.New()
			dbruntime.RegisterBuiltins(m, nil)
			defer m.Close()
			if _, err := m.ConnectSession(ctx, p, cfg.Secret); err != nil {
				t.Fatal(err)
			}
			runtime := EngineRuntime(m.Session)
			active := true
			s := New(Dependencies{Runtime: func() Runtime { return runtime }, Connected: runtime.IsConnected, Active: func(*Document) bool { return active }, QueryDialect: func(int64) string { return p.InfluxDBOptions.Language }, Namespace: m.Namespace})
			defer s.CloseAll()
			source := influx154Read(language)
			read := s.Open(15901, source, p.ID, p.Database, false)
			never := s.Open(15902, source, p.ID, p.Database, false)
			s.Prepare(read)
			influx154Wait(t, s, func() bool { return !read.Preparing() })
			influx154Run(t, s, read, source)
			receipt := read.Result().NativeJSON
			saved := s.Snapshot(read.id, []uint64{read.id, never.id})
			store, _ := documentStore()
			saved.Revision = 1
			if err := store.SaveWorkspace(ctx, saved); err != nil {
				t.Fatal(err)
			}
			saved, err := store.LoadWorkspace(ctx)
			if err != nil {
				t.Fatal(err)
			}
			namedRecord := queries.Named{ID: "original-native", Name: "Native", Text: source, ProfileID: p.ID, Database: p.Database, QueryLanguage: language, Revision: 1}
			if err = store.SaveNamed(ctx, namedRecord); err != nil {
				t.Fatal(err)
			}
			names, err := store.ListNamed(ctx, p.ID)
			if err != nil || len(names) != 1 || names[0].QueryLanguage != language {
				t.Fatal("encrypted named persistence lost language", err)
			}
			raw, e := json.Marshal(saved)
			if e != nil {
				t.Fatal(e)
			}
			var decoded queries.Workspace
			if json.Unmarshal(raw, &decoded) != nil {
				t.Fatal("snapshot encoding")
			}
			if len(decoded.Documents) != 2 || decoded.Documents[0].QueryLanguage != language || decoded.Documents[1].QueryLanguage != language {
				t.Fatal("snapshot lost language")
			}
			// Disconnect and reconnect the same public profile ID with a different native parser.
			s.DisconnectProfile(p.ID)
			if e = m.Disconnect(p.ID); e != nil {
				t.Fatal(e)
			}
			original := p
			p.InfluxDBOptions.Language = "flux"
			p.Database = cfg.Config.Database
			if language == "flux" {
				p.InfluxDBOptions.Language = "influxql"
				p.Database = cfg.Database
			}
			if _, e = m.ConnectSession(ctx, p, cfg.Secret); e != nil {
				t.Fatal(e)
			}
			// Existing read and never-run documents must reject the replacement before preconnect.
			for _, d := range []*Document{read, never} {
				s.Recover(d)
				if !d.NeedsRecovery() || d.Preparing() || d.Loading() || d.Error() != queryLanguageMismatch().Error() || d.Editor.Buffer.String() != source || d.queryLanguage != language {
					t.Fatal("changed-mode recovery accepted", d.Error())
				}
			}
			if read.Result() == nil || read.Result().NativeJSON != receipt {
				t.Fatal("mode rejection replaced receipt")
			}
			active = false
			s.Recover(read)
			if !read.NeedsRecovery() {
				t.Fatal("parked language changed")
			}
			active = true
			restoredSnapshot := decoded.Documents[0]
			restoredSnapshot.ID = 15903
			restored := s.RestoreDocument(restoredSnapshot)
			s.Recover(restored)
			if !restored.NeedsRecovery() || restored.queryLanguage != language || restored.Error() != queryLanguageMismatch().Error() {
				t.Fatal("restored snapshot changed parser")
			}
			named := s.Open(15904, "", 0, "", false)
			s.OpenNamed(named, queries.Named{ID: "original-native", Name: "Native", Text: source, ProfileID: p.ID, Database: original.Database, QueryLanguage: language})
			s.Recover(named)
			if !named.NeedsRecovery() || named.queryLanguage != language || named.Error() != queryLanguageMismatch().Error() {
				t.Fatal("named query changed parser")
			}
			s.Rebind(named, p.ID)
			if named.queryLanguage != language || named.Error() != queryLanguageMismatch().Error() {
				t.Fatal("rebind changed parser")
			}
			// A new document may use the changed profile; the old documents stay untouched.
			fresh := s.Open(15905, influx154Read(p.InfluxDBOptions.Language), p.ID, p.Database, false)
			s.Prepare(fresh)
			influx154Wait(t, s, func() bool { return !fresh.Preparing() })
			influx154Run(t, s, fresh, influx154Read(p.InfluxDBOptions.Language))
			s.Close(fresh)
			if e = m.Disconnect(p.ID); e != nil {
				t.Fatal(e)
			}
			p = original
			if _, e = m.ConnectSession(ctx, p, cfg.Secret); e != nil {
				t.Fatal(e)
			}
			for _, d := range []*Document{read, never, restored, named} {
				s.Recover(d)
				influx154Wait(t, s, func() bool { return !d.Preparing() })
				if d.NeedsRecovery() || d.Error() != "" || d.Editor.Buffer.String() != source {
					t.Fatal("original-mode recovery failed", d.Error())
				}
				if d != read && d.Result() != nil {
					t.Fatal("recovery replayed original text")
				}
				influx154Run(t, s, d, source)
			}
			influx154Evidence(t, f, "public159-language-"+language, map[string]any{"workspace": decoded, "result": read.Result(), "same_profile_mode_rejected": true, "named_and_snapshot_preserved": true, "never_run_preserved": true, "explicit_original_recovery": true})
		})
	}
}

func TestInfluxDBNativePublicUnknownReceiptRejectsChangedMode(t *testing.T) {
	f := influx154Native(t)
	ctx := context.Background()
	cfg := f.Fault
	p := influx159Profile(t, cfg, "influxql")
	original := p
	m := dbruntime.New()
	dbruntime.RegisterBuiltins(m, nil)
	defer m.Close()
	if _, e := m.ConnectSession(ctx, p, cfg.Secret); e != nil {
		t.Fatal(e)
	}
	runtime := EngineRuntime(m.Session)
	s := New(Dependencies{Runtime: func() Runtime { return runtime }, Connected: runtime.IsConnected, QueryDialect: func(int64) string { return p.InfluxDBOptions.Language }, Namespace: m.Namespace})
	defer s.CloseAll()
	source := `CREATE DATABASE "fault159_language"`
	d := s.Open(15910, source, p.ID, p.Database, false)
	s.Prepare(d)
	influx154Wait(t, s, func() bool { return !d.Preparing() })
	s.RunAll(nil, d)
	influx154Wait(t, s, func() bool { return !d.Loading() })
	if d.queryRecovery == nil || d.Result() == nil || d.Result().Recovery == nil {
		t.Fatal("missing original uncertainty", d.Error())
	}
	receipt := d.Result().NativeJSON
	unknown := d.queryRecovery
	s.DisconnectProfile(p.ID)
	if e := m.Disconnect(p.ID); e != nil {
		t.Fatal(e)
	}
	p = influx159Profile(t, f.FluxFault, "flux")
	if _, e := m.ConnectSession(ctx, p, f.FluxFault.Secret); e != nil {
		t.Fatal(e)
	}
	s.Recover(d)
	if !d.NeedsRecovery() || d.Error() != queryLanguageMismatch().Error() || d.queryRecovery != unknown || d.Result().NativeJSON != receipt {
		t.Fatal("changed mode altered unknown receipt", d.Error())
	}
	if e := m.Disconnect(p.ID); e != nil {
		t.Fatal(e)
	}
	p = original
	if _, e := m.ConnectSession(ctx, p, cfg.Secret); e != nil {
		t.Fatal(e)
	}
	s.Recover(d)
	influx154Wait(t, s, func() bool { return !d.Preparing() })
	if d.NeedsRecovery() || d.Error() != "" || d.queryRecovery == nil || d.Result().NativeJSON != receipt {
		t.Fatal("original receipt recovery", d.Error())
	}
	// A repeat write remains blocked by the original acknowledgement, including after a read.
	s.RunAll(nil, d)
	influx154Wait(t, s, func() bool { return !d.Loading() })
	if d.Error() == "" || d.Result().Recovery == nil {
		t.Fatal("uncertain mutation replayed")
	}
	influx154Run(t, s, d, `SHOW DATABASES`)
	if d.queryRecovery == nil || d.Result().Recovery == nil {
		t.Fatal("later read promoted unknown write")
	}
	influx154Evidence(t, f, "public159-unknown-language", map[string]any{"original_receipt": receipt, "later_read": d.Result(), "changed_mode_rejected": true, "no_replayed_write": true})
}
