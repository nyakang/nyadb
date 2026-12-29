package hbase

import (
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestHBaseTLSRequireKeepsCertificateVerificationByDefault(t *testing.T) {
	p, err := connections.Defaults(connections.HBase)
	if err != nil {
		t.Fatal(err)
	}
	p.TLSMode = "require"
	cfg, err := hbaseTLSConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg == nil || cfg.InsecureSkipVerify {
		t.Fatal("require must retain system certificate verification")
	}
	p.HBaseOptions.InsecureSkipVerify = true
	cfg, err = hbaseTLSConfig(p)
	if err != nil || cfg == nil || !cfg.InsecureSkipVerify {
		t.Fatalf("explicit insecure_skip_verify was not applied: cfg=%+v err=%v", cfg, err)
	}
}
