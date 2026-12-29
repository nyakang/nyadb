package iotdb

import (
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestIoTDBTLSRequireKeepsCertificateVerificationByDefault(t *testing.T) {
	p, err := connections.Defaults(connections.IoTDB)
	if err != nil {
		t.Fatal(err)
	}
	p.TLSMode = "require"
	s := &Session{profile: p}
	cfg, err := s.tlsConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg == nil || cfg.Config == nil || cfg.Config.InsecureSkipVerify {
		t.Fatal("require must retain system certificate verification")
	}
	p.IoTDBOptions.InsecureSkipVerify = true
	s.profile = p
	cfg, err = s.tlsConfig()
	if err != nil || cfg == nil || cfg.Config == nil || !cfg.Config.InsecureSkipVerify {
		t.Fatalf("explicit insecure_skip_verify was not applied: cfg=%+v err=%v", cfg, err)
	}
}
