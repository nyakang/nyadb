package localdb

import (
	"context"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestKWDBRestartPreservesPostgreSQLOptionsAndIdentity(t *testing.T) {
	store, path, db := openStore(t)
	ctx := context.Background()
	p, _ := connections.Defaults(connections.KWDB)
	p.Name = "KWDB persisted"
	p.PostgreSQLOptions.CAFile = "/fixture/kwdb-ca.crt"
	p.PostgreSQLOptions.DefaultSchema = "app"
	p.PostgreSQLOptions.SQLMaxConnections = 3
	saved, err := store.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := NewProfileStore(reopened).Get(ctx, saved.ID)
	if err != nil || got.Kind != connections.KWDB || got.Port != 26257 || got.Database != "defaultdb" || got.PostgreSQLOptions != saved.PostgreSQLOptions {
		t.Fatalf("KWDB restart lost identity/options: %v %#v", err, got)
	}
}
