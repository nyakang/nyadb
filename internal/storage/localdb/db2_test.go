package localdb

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestDB2PinnedOptionsRestartCloneAndRejectForeignOrSecretFields(t *testing.T) {
	store, path, db := openStore(t)
	p, _ := connections.Defaults(connections.DB2)
	p.Name = "original DB2"
	p.TLSMode = "verify-full"
	p.DB2Options.CertificateFile = filepath.Join(t.TempDir(), "cert.pem")
	p.Database = `NYADBIT`
	p.Username = " original user "
	p.DB2Options.DriverVersion = "original-0.4.8"
	p.DB2Options.DriverSHA256 = strings.Repeat("b", 64)
	p.DB2Options.DriverDirectory = t.TempDir()
	p.DB2Options.ConnectTimeoutSeconds = 45
	p.DB2Options.QueryTimeoutSeconds = 20
	saved, err := store.Create(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	store = NewProfileStore(reopened)
	got, err := store.Get(context.Background(), saved.ID)
	if err != nil || got.TLSMode != p.TLSMode || got.DB2Options != p.DB2Options || got.Database != p.Database || got.Username != p.Username {
		t.Fatal("restart changed original settings", err)
	}
	clone, err := connections.NewService(store).Duplicate(context.Background(), saved.ID, "clone")
	if err != nil || clone.ID == saved.ID || clone.TLSMode != got.TLSMode || clone.DB2Options != got.DB2Options {
		t.Fatal("clone changed driver pin", err)
	}
	valid, err := encodeProfileOptions(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"", `{"version":1,"kind":"db2","db2":null}`, strings.Replace(valid, `"driver_version":`, `"password":"secret","driver_version":`, 1), strings.Replace(valid, `"db2":`, `"trino":`, 1), strings.Replace(valid, `"version":1`, `"version":1,"Version":1`, 1)} {
		original := got
		if err := decodeEngineOptions(&original, raw); err == nil {
			t.Fatal("empty/secret/foreign/duplicate saved envelope accepted")
		}
	}
	var encoded map[string]json.RawMessage
	if json.Unmarshal([]byte(valid), &encoded) != nil {
		t.Fatal("canonical public envelope missing")
	}
	foreign, _ := connections.Defaults(connections.MySQL)
	if err := decodeEngineOptions(&foreign, valid); err == nil {
		t.Fatal("DB2 options migrated into another engine")
	}
}

func TestDB2LegacyPlaintextProfile(t *testing.T) {
	p, _ := connections.Defaults(connections.DB2)
	p.Name, p.Database, p.TLSMode = "Legacy", "SAMPLE", ""
	const legacy = `{"version":1,"kind":"db2","db2":{"version":1,"connect_timeout_seconds":45,"query_timeout_seconds":25}}`
	if err := decodeEngineOptions(&p, legacy); err != nil || p.TLSMode != "disable" || p.DB2Options.CertificateFile != "" || p.DB2Options.ConnectTimeoutSeconds != 45 || p.DB2Options.QueryTimeoutSeconds != 25 {
		t.Fatal("legacy Db2 transport or timeout changed", err)
	}
}
