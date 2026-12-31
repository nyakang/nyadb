package connectioneditor

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestSchemaAgentURIKeepsOnlyMatchingDriver(t *testing.T) {
	for _, test := range []struct {
		kind               connections.Kind
		port, user, prefix string
	}{
		{connections.Vastbase, "5432", "vastbase", "jdbc:vastbase"},
		{connections.Cache, "1972", "_SYSTEM", "jdbc:cache"},
		{connections.UXDB, "52025", "uxdb", "jdbc:uxdb"},
		{connections.Vertica, "5433", "dbadmin", "jdbc:vertica"},
		{connections.HighGo, "5866", "highgo", "jdbc:highgo"},
		{connections.GBase8a, "5258", "gbasedbt", "jdbc:gbase8a"},
		{connections.GBase8s, "9088", "gbasedbt", "jdbc:gbase8s"},
		{connections.GBase8c, "5432", "gbase", "jdbc:gbase8c"},
		{connections.Oscar, "2003", "SYSDBA", "jdbc:oscar"},
		{connections.Xugu, "5138", "", "jdbc:xugu"}, {connections.YashanDB, "1688", "sys", "jdbc:yasdb"},
	} {
		t.Run(string(test.kind), func(t *testing.T) {
			s := New(Dependencies{})
			defer s.Close()
			if err := s.OpenNew(test.kind, ""); err != nil {
				t.Fatal(err)
			}
			if s.connectionPort != test.port || s.connectionDraft.Username != test.user {
				t.Fatal("defaults")
			}
			d := connections.ManagedDriver{Key: string(test.kind), Profiles: []string{string(test.kind)}, Version: "1.2.3", SHA256: strings.Repeat("a", 64), Directory: t.TempDir()}
			s.selectSchemaAgentDriver(d)
			s.BeginURIFromEditor()
			if err := s.ImportURI(test.prefix + "://tester:p%40ss@localhost:3210/Mixed_Case"); err != nil {
				t.Fatal(err)
			}
			p := s.connectionDraft
			if p.SchemaAgentOptions.DriverSHA256 != d.SHA256 || p.Database != "Mixed_Case" || s.connectionPort != "3210" || s.connectionSecret != "p@ss" {
				t.Fatal("lost pin or target")
			}
			d.Key = "iris"
			d.Version = "other"
			s.selectSchemaAgentDriver(d)
			if s.driverWork.message == "" || s.connectionDraft.SchemaAgentOptions.DriverVersion != "1.2.3" {
				t.Fatal("replaced pin with foreign driver")
			}
			s.schemaAgentNumbers[1] = "3601"
			if _, err := s.validateSchemaAgentDraft(p); err == nil {
				t.Fatal("invalid timeout")
			}
			if test.kind == connections.Xugu {
				s.schemaAgentNumbers[1] = "30"
				s.connectionSecret = "x;Port=123"
				if _, err := s.validateSchemaAgentDraft(p); err == nil {
					t.Fatal("invalid native DSN")
				}
			}
		})
	}
}

func TestVastbaseTLSURIAndPicker(t *testing.T) {
	s := New(Dependencies{})
	defer s.Close()
	if err := s.OpenNew(connections.Vastbase, ""); err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(t.TempDir(), "ca.pem")
	pick := func() { s.SelectEngineFile(VastbaseCAFile, -1, s.EngineFileVersion(), ca) }
	pick()
	if s.connectionDraft.SchemaAgentOptions.CAFile != "" {
		t.Fatal("accepted CA for disabled TLS")
	}
	apply := func(uri, mode, file string) {
		t.Helper()
		s.BeginURIFromEditor()
		if err := s.ImportURI("jdbc:vastbase://user@" + uri); err != nil {
			t.Fatal(err)
		}
		if s.connectionDraft.TLSMode != mode || s.connectionDraft.SchemaAgentOptions.CAFile != file {
			t.Fatal("wrong TLS settings after URI", uri)
		}
	}
	apply("host/db?sslmode=verify-full", "verify-full", "")
	pick()
	apply("host/next", "verify-full", ca)
	apply("host/db?sslmode=verify-ca", "verify-ca", ca)
	stale := s.EngineFileVersion()
	apply("host:6000/db", "verify-ca", "")
	s.SelectEngineFile(VastbaseCAFile, -1, stale, ca)
	if s.connectionDraft.SchemaAgentOptions.CAFile != "" {
		t.Fatal("accepted stale CA")
	}
	pick()
	apply("other:6000/db", "verify-ca", "")
	pick()
	apply("other:6000/db?sslmode=require", "require", "")
	pick()
	if s.connectionDraft.SchemaAgentOptions.CAFile != "" {
		t.Fatal("accepted CA without verification")
	}
}

func TestVastbaseClientIdentityURI(t *testing.T) {
	dir := t.TempDir()
	cert, key := filepath.Join(dir, "client.crt"), filepath.Join(dir, "client.key")
	for _, tc := range []struct {
		uri  string
		keep bool
	}{
		{"user@host/next", true},
		{"user@host/next?sslmode=verify-full", true},
		{"user@other/next", false},
		{"other@host/next", false},
		{"user@host:6000/next", false},
		{"user@host/next?sslmode=require", false},
		{"user@host/next?sslmode=disable", false},
	} {
		s := New(Dependencies{})
		if err := s.ImportURI("vastbase://user@host/db?sslmode=verify-full"); err != nil {
			t.Fatal(err)
		}
		v := s.EngineFileVersion()
		s.SelectEngineFile(VastbaseCertificateFile, -1, v, cert)
		s.SelectEngineFile(VastbaseKeyFile, -1, v, key)
		s.BeginURIFromEditor()
		if err := s.ImportURI("vastbase://" + tc.uri); err != nil {
			t.Fatal(err)
		}
		s.SelectEngineFile(VastbaseKeyFile, -1, v, "stale.key")
		a := s.connectionDraft.SchemaAgentOptions
		if tc.keep && (a.ClientCertFile != cert || a.ClientKeyFile != key) || !tc.keep && (a.ClientCertFile != "" || a.ClientKeyFile != "") {
			t.Fatal(tc.uri)
		}
		s.Close()
	}
}

func TestHighGoTLSProfileIsolation(t *testing.T) {
	s := New(Dependencies{})
	defer s.Close()
	if err := s.ImportURI("jdbc:highgo://user@host/db?sslmode=verify-full"); err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(t.TempDir(), "root ca.pem")
	v := s.EngineFileVersion()
	s.SelectEngineFile(VastbaseCAFile, -1, v, ca)
	s.SelectEngineFile(VastbaseCertificateFile, -1, v, ca)
	if a := s.connectionDraft.SchemaAgentOptions; a.CAFile != "" || a.ClientCertFile != "" {
		t.Fatal("foreign TLS file")
	}
	s.SelectEngineFile(HighGoCAFile, -1, v, ca)
	s.BeginURIFromEditor()
	if err := s.ImportURI("highgo://user@host/db2"); err != nil {
		t.Fatal(err)
	}
	if p := s.connectionDraft; p.TLSMode != "verify-full" || p.SchemaAgentOptions.CAFile != ca {
		t.Fatal("lost TLS policy")
	}
	s.BeginURIFromEditor()
	if err := s.ImportURI("highgo://user@other/db"); err != nil {
		t.Fatal(err)
	}
	s.SelectEngineFile(HighGoCAFile, -1, v, ca)
	if p := s.connectionDraft; p.TLSMode != "verify-full" || p.SchemaAgentOptions.CAFile != "" {
		t.Fatal("reused trust on another host")
	}
}
