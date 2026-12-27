package localdb

import (
	"context"
	"github.com/nyakang/nyadb/internal/services/connections"
	"reflect"
	"testing"
)

func TestNacosSavedOptionsRoundTrip(t *testing.T) {
	s, path, _ := openStore(t)
	p, err := connections.Defaults(connections.Nacos)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "native Nacos"
	p.NacosOptions.ContextPath = "/gateway/nacos"
	p.NacosOptions.NamespaceID = "dev"
	p.NacosOptions.TLSSkipVerify = true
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
		t.Fatalf("saved Nacos settings changed: %v", err)
	}
}
