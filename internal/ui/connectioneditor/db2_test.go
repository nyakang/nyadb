package connectioneditor

import (
	"path/filepath"
	"testing"
)

func TestDB2CertificatePickerAndURI(t *testing.T) {
	s := New(Dependencies{})
	defer s.Close()
	if err := s.ImportURI("jdbc:db2://db:50001/sample:sslConnection=true;"); err != nil {
		t.Fatal(err)
	}
	cert := filepath.Join(t.TempDir(), "server.pem")
	v := s.EngineFileVersion()
	s.SelectEngineFile(DB2ServerCertificateFile, -1, v, cert)
	s.BeginURIFromEditor()
	if err := s.ImportURI("db2://db:50001/other"); err != nil {
		t.Fatal(err)
	}
	if p := s.connectionDraft; p.TLSMode != "verify-full" || p.DB2Options.CertificateFile != cert {
		t.Fatal("omitted properties lost TLS")
	}
	s.BeginURIFromEditor()
	if err := s.ImportURI("db2://elsewhere:50001/sample"); err != nil {
		t.Fatal(err)
	}
	s.SelectEngineFile(DB2ServerCertificateFile, -1, v, cert)
	if p := s.connectionDraft; p.TLSMode != "verify-full" || p.DB2Options.CertificateFile != "" {
		t.Fatal("reused local trust on replacement")
	}
}
