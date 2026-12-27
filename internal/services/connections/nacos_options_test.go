package connections_test

import (
	"github.com/nyakang/nyadb/internal/services/connections"
	"strings"
	"testing"
)

func TestNacosDefaultsURIAndValidation(t *testing.T) {
	p, err := connections.Defaults(connections.Nacos)
	if err != nil || p.Port != 8848 || p.NacosOptions.ContextPath != "/nacos" {
		t.Fatalf("defaults: %+v %v", p, err)
	}
	u, err := connections.ParseURI("nacos://admin:secret@127.0.0.1:8848/nacos")
	if err != nil || u.Profile.Kind != connections.Nacos || u.Password != "secret" || u.Profile.Username != "admin" {
		t.Fatalf("URI: %+v %v", u, err)
	}
	tls, err := connections.ParseURI("nacoss://127.0.0.1:8848")
	if err != nil || tls.Profile.TLSMode != "require" {
		t.Fatalf("TLS URI: %+v %v", tls, err)
	}
	p.Name = "fixture"
	p.Host = "bad host"
	if _, err := connections.NormalizeProfile(p); err == nil || !strings.Contains(err.Error(), "Nacos") {
		t.Fatal("invalid Nacos host accepted: ", err)
	}
}
