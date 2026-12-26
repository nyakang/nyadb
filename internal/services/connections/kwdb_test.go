package connections_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestKWDBProductIdentityURIAndCapabilities(t *testing.T) {
	p, err := connections.Defaults(connections.KWDB)
	if err != nil || p.Kind != connections.KWDB || p.Port != 26257 || p.Database != "defaultdb" || p.Username != "root" || p.TLSMode != "disable" || !p.Kind.IsPostgreSQLFamily() || p.Kind.IsMySQLFamily() {
		t.Fatalf("KWDB defaults: %v %#v", err, p)
	}
	i, err := connections.ParseURI("kwdb://root:private%40secret@kwdb.example/app?sslmode=disable")
	if err != nil || i.Profile.Kind != connections.KWDB || i.Profile.Port != 26257 || i.Profile.Database != "app" || i.Password != "private@secret" {
		t.Fatalf("KWDB URI identity: %v %#v", err, i)
	}
	alias, err := connections.ParseURI("kwdb://root@localhost")
	if err != nil || alias.Profile.Kind != connections.KWDB || alias.Profile.Database != "defaultdb" || alias.Profile.TLSMode != "disable" {
		t.Fatalf("KWDB URI defaults: %v %#v", err, alias)
	}
	withSchema, err := connections.ParseURI("kwdb://root@localhost/app?schema=analytics&sslmode=disable")
	if err != nil || withSchema.Profile.PostgreSQLOptions.DefaultSchema != "analytics" {
		t.Fatalf("KWDB URI schema: %v %#v", err, withSchema)
	}
	raw, _ := json.Marshal(i.Profile)
	if strings.Contains(string(raw), "private") {
		t.Fatal("KWDB URI password persisted")
	}
	d, ok := connections.Describe(connections.KWDB)
	if !ok || d.Label != "KWDB" || d.ClientFamily != "postgres" || d.Dialect != "kwdb" || d.DefaultPort != 26257 || !d.Capabilities.Objects || !d.Capabilities.Query || !d.Capabilities.Metadata || !d.Capabilities.EditableTables || !d.Capabilities.DesignTables || d.Capabilities.Explain || d.Capabilities.Backup || d.Capabilities.Accounts {
		t.Fatalf("KWDB descriptor: %#v", d)
	}
	if _, err := connections.NormalizeProfile(connections.Profile{Name: "kwdb", Kind: connections.KWDB, Host: "localhost", Port: 26257, Database: "defaultdb", Username: "root"}); err != nil {
		t.Fatalf("KWDB normalization: %v", err)
	}
	for _, uri := range []string{"kwdb://root@host:0/defaultdb", "kwdb://root@host/defaultdb?sslmode=invalid"} {
		if _, err := connections.ParseURI(uri); err == nil {
			t.Fatalf("invalid KWDB URI accepted: %s", uri)
		}
	}
}
