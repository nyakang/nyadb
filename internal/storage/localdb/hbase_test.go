package localdb

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestHBaseSavedOptionsRoundTripAndRejectAmbiguousEnvelope(t *testing.T) {
	s, path, _ := openStore(t)
	p, err := connections.Defaults(connections.HBase)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "native HBase"
	p.HBaseOptions.ReadOnly = true
	p.HBaseOptions.QueryTimeoutSeconds = 120
	created, err := s.Create(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := NewProfileStore(db).Get(context.Background(), created.ID)
	if err != nil || !reflect.DeepEqual(got, created) {
		t.Fatalf("saved HBase settings changed: %v", err)
	}
	raw, err := encodeProfileOptions(created)
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", "{}", raw + "{}", strings.Replace(raw, `"hbase":`, `"HBase":`, 1), strings.Replace(raw, `"query_timeout_seconds":120`, `"query_timeout_seconds":120,"Query_Timeout_Seconds":1`, 1), strings.Replace(raw, `"version":1`, `"version":2`, 1), strings.TrimSuffix(raw, "}") + `,"postgresql":null}`} {
		q := created
		if decodeEngineOptions(&q, invalid) == nil {
			t.Fatalf("ambiguous HBase options admitted: %s", invalid)
		}
	}
	legacy, _ := connections.Defaults(connections.PostgreSQL)
	legacy.Name = "legacy"
	if err = decodeEngineOptions(&legacy, ""); err != nil || legacy.PostgreSQLOptions != connections.DefaultPostgreSQLOptions() {
		t.Fatal("legacy decoding changed")
	}
}
