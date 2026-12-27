package localdb

import (
	"context"
	"github.com/nyakang/nyadb/internal/services/connections"
	"reflect"
	"testing"
)

func TestMQTTSavedOptionsRoundTrip(t *testing.T) {
	s, path, _ := openStore(t)
	p, err := connections.Defaults(connections.MQTT)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "native MQTT"
	p.MQTTOptions.ClientID = "nyadb-test"
	p.MQTTOptions.ProtocolVersion = "v4"
	p.MQTTOptions.TLSSkipVerify = true
	p.MQTTOptions.SavedTopics = []connections.MQTTTopic{{Topic: "factory/#", Alias: "factory", QoS: 1, NoLocal: true, Enabled: true}}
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
		t.Fatalf("saved MQTT settings changed: %v", err)
	}
}
