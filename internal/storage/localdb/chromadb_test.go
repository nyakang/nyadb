package localdb

import (
	"context"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestChromaSavedProfileRestartAndStrictEnvelope(t *testing.T) {
	store, path, db := openStore(t)
	ctx := context.Background()
	p, _ := connections.Defaults(connections.ChromaDB)
	p.Name, p.Username, p.Database = "native", " original tenant ", "original database"
	p.ChromaOptions.Auth, p.TLSMode, p.ChromaOptions.ServerName = "token", "verify-full", "native.local"
	p, err := store.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	valid, err := encodeProfileOptions(p)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store = NewProfileStore(db)
	got, err := store.Get(ctx, p.ID)
	if err != nil || got.ChromaOptions != p.ChromaOptions || got.Username != p.Username || got.Database != p.Database {
		t.Fatal("restart lost original native options", err)
	}
	invalid := []string{"", "{}", valid + " {}"}
	for _, replacement := range [][2]string{
		{`"auth":"token"`, `"auth":"token","Auth":"none"`}, {`"auth":"token"`, `"auth":null`},
		{`"auth":"token",`, ``}, {`"request_timeout_seconds":40`, `"request_timeout_seconds":0`},
		{`"request_timeout_seconds":40`, `"request_timeout_seconds":null`}, {`"auth":"token"`, `"auth":"token","token":"private"`},
		{`"kind":"chromadb"`, `"kind":"qdrant"`}, {`"server_name":"native.local"`, `"server_name":"\ud800"`},
	} {
		raw := strings.Replace(valid, replacement[0], replacement[1], 1)
		if raw == valid {
			t.Fatal("invalid fixture did not match")
		}
		invalid = append(invalid, raw)
	}
	for _, raw := range invalid {
		if _, err = db.Exec("UPDATE connection_profiles SET mysql_advanced_json=? WHERE id=?", raw, p.ID); err != nil {
			t.Fatal(err)
		}
		if _, err = store.Get(ctx, p.ID); err == nil {
			t.Fatal("damaged native settings accepted")
		}
	}
	other, _ := connections.Defaults(connections.PostgreSQL)
	other.Name = "foreign"
	other, err = store.Create(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	foreign := strings.Replace(valid, `"kind":"chromadb"`, `"kind":"postgresql","postgresql":{"version":1}`, 1)
	if _, err = db.Exec("UPDATE connection_profiles SET mysql_advanced_json=? WHERE id=?", foreign, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Get(ctx, other.ID); err == nil {
		t.Fatal("Chroma options accepted by foreign engine")
	}
}
