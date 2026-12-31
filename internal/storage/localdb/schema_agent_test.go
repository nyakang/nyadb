package localdb

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestSchemaAgentPinIsolation(t *testing.T) {
	store, _, db := openStore(t)
	defer db.Close()
	for _, kind := range []connections.Kind{connections.Xugu, connections.YashanDB, connections.Oscar, connections.Vastbase, connections.GBase8a, connections.GBase8s, connections.GBase8c, connections.HighGo, connections.UXDB, connections.Cache, connections.Vertica} {
		p, _ := connections.Defaults(kind)
		p.Name, p.Database, p.Username = string(kind), "Mixed_Case", "tester"
		p.SchemaAgentOptions.DriverVersion = "1.2.3"
		p.SchemaAgentOptions.DriverSHA256 = strings.Repeat("e", 64)
		p.SchemaAgentOptions.DriverDirectory = t.TempDir()
		p.SchemaAgentOptions.QueryTimeoutSeconds = 33
		if kind.SupportsSchemaAgentTLS() {
			p.TLSMode = "verify-full"
			p.SchemaAgentOptions.CAFile = filepath.Join(t.TempDir(), "root.pem")
		}
		if kind == connections.Vastbase {
			p.SchemaAgentOptions.ClientCertFile = filepath.Join(t.TempDir(), "client.pem")
			p.SchemaAgentOptions.ClientKeyFile = filepath.Join(t.TempDir(), "key.pem")
		}
		saved, err := store.Create(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		copy, err := connections.NewService(store).Duplicate(context.Background(), saved.ID, p.Name+" copy")
		if err != nil || copy.ID == saved.ID || copy.SchemaAgentOptions != p.SchemaAgentOptions || copy.Database != p.Database || copy.Kind != kind || copy.TLSMode != p.TLSMode {
			t.Fatal("lost pin on clone", err)
		}
		raw, err := encodeProfileOptions(copy)
		if err != nil {
			t.Fatal(err)
		}
		other := connections.Xugu
		if kind == other {
			other = connections.YashanDB
		}
		key := "\"" + string(kind) + "\":"
		for _, bad := range []string{"", strings.Replace(raw, key, "\""+string(other)+"\":", 1), strings.Replace(raw, key, key+"null,"+key, 1), strings.Replace(raw, "\"driver_version\":", "\"password\":\"bad\",\"driver_version\":", 1)} {
			target := p
			if err := decodeEngineOptions(&target, bad); err == nil {
				t.Error("accepted foreign or malformed envelope", kind)
			}
		}
	}
}

func TestVastbaseLegacyPlaintextProfile(t *testing.T) {
	p, _ := connections.Defaults(connections.Vastbase)
	p.Name, p.Database, p.TLSMode = "Legacy", "db", ""
	const legacy = `{"version":1,"kind":"vastbase","vastbase":{"version":1,"connect_timeout_seconds":30,"query_timeout_seconds":0}}`
	if err := decodeEngineOptions(&p, legacy); err != nil || p.TLSMode != "disable" || p.SchemaAgentOptions.CAFile != "" {
		t.Fatal("legacy TLS mode", err)
	}
	raw, err := encodeProfileOptions(p)
	if err != nil || strings.Contains(raw, "ca_file") {
		t.Fatal("unexpected CA", err)
	}
}

func TestSchemaAgentLegacyJDBCTLSDefault(t *testing.T) {
	for kind, mode := range map[connections.Kind]string{connections.HighGo: "prefer", connections.GBase8c: "disable"} {
		p, _ := connections.Defaults(kind)
		p.Name, p.Database, p.TLSMode = "Legacy", "db", ""
		const legacy = `{"version":1,"kind":"PRODUCT","PRODUCT":{"version":1,"connect_timeout_seconds":30,"query_timeout_seconds":0}}`
		if err := decodeEngineOptions(&p, strings.ReplaceAll(legacy, "PRODUCT", string(kind))); err != nil || p.TLSMode != mode {
			t.Fatal(kind, err)
		}
	}
}
