package connections_test

import (
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestIgniteDefaultsDescriptorAndURI(t *testing.T) {
	p, err := connections.Defaults(connections.Ignite)
	if err != nil || p.Port != 10800 || p.Database != "PUBLIC" {
		t.Fatalf("Ignite defaults=%+v err=%v", p, err)
	}
	p.ID, p.Name = 1, "Ignite"
	if _, err := connections.NormalizeProfile(p); err != nil {
		t.Fatal(err)
	}
	d, ok := connections.Describe(connections.Ignite)
	if !ok || d.DefaultPort != 10800 || !d.Capabilities.Query || !d.Capabilities.Metadata {
		t.Fatalf("Ignite descriptor=%+v registered=%v", d, ok)
	}
	parsed, err := connections.ParseURI("ignite://ignite@127.0.0.1:10800/PUBLIC")
	if err != nil || parsed.Profile.Kind != connections.Ignite || parsed.Profile.Database != "PUBLIC" {
		t.Fatalf("Ignite URI=%+v err=%v", parsed, err)
	}
}

func TestIgnite3DefaultsDescriptorAndURI(t *testing.T) {
	p, err := connections.Defaults(connections.Ignite3)
	if err != nil || p.Port != 10800 || p.Database != "PUBLIC" {
		t.Fatalf("Ignite3 defaults=%+v err=%v", p, err)
	}
	p.ID, p.Name = 2, "Ignite 3"
	if _, err := connections.NormalizeProfile(p); err != nil {
		t.Fatal(err)
	}
	d, ok := connections.Describe(connections.Ignite3)
	if !ok || d.DefaultPort != 10800 || d.ClientFamily != "ignite3" || !d.Capabilities.Query || !d.Capabilities.Metadata {
		t.Fatalf("Ignite3 descriptor=%+v registered=%v", d, ok)
	}
	parsed, err := connections.ParseURI("ignite3://ignite@127.0.0.1:10800/PUBLIC")
	if err != nil || parsed.Profile.Kind != connections.Ignite3 || parsed.Profile.Database != "PUBLIC" {
		t.Fatalf("Ignite3 URI=%+v err=%v", parsed, err)
	}
}

func TestHiveDefaultsDescriptorAndURI(t *testing.T) {
	p, err := connections.Defaults(connections.Hive)
	if err != nil || p.Port != 10000 || p.Database != "default" {
		t.Fatalf("Hive defaults=%+v err=%v", p, err)
	}
	p.ID, p.Name = 3, "Hive"
	if _, err := connections.NormalizeProfile(p); err != nil {
		t.Fatal(err)
	}
	d, ok := connections.Describe(connections.Hive)
	if !ok || d.DefaultPort != 10000 || d.ClientFamily != "hive" || !d.Capabilities.Query || !d.Capabilities.Metadata {
		t.Fatalf("Hive descriptor=%+v registered=%v", d, ok)
	}
	parsed, err := connections.ParseURI("hive://hive@127.0.0.1:10000/default")
	if err != nil || parsed.Profile.Kind != connections.Hive || parsed.Profile.Database != "default" {
		t.Fatalf("Hive URI=%+v err=%v", parsed, err)
	}
}

func TestSparkDefaultsDescriptorAndURI(t *testing.T) {
	p, err := connections.Defaults(connections.Spark)
	if err != nil || p.Port != 10001 || p.Database != "default" {
		t.Fatalf("Spark defaults=%+v err=%v", p, err)
	}
	p.ID, p.Name = 4, "Spark SQL"
	if _, err := connections.NormalizeProfile(p); err != nil {
		t.Fatal(err)
	}
	d, ok := connections.Describe(connections.Spark)
	if !ok || d.DefaultPort != 10001 || d.ClientFamily != "spark" || !d.Capabilities.Query || !d.Capabilities.Metadata {
		t.Fatalf("Spark descriptor=%+v registered=%v", d, ok)
	}
	parsed, err := connections.ParseURI("spark://spark@127.0.0.1:10001/default")
	if err != nil || parsed.Profile.Kind != connections.Spark || parsed.Profile.Database != "default" {
		t.Fatalf("Spark URI=%+v err=%v", parsed, err)
	}
}

func TestNebulaGraphDefaultsDescriptorAndURI(t *testing.T) {
	p, err := connections.Defaults(connections.NebulaGraph)
	if err != nil || p.Port != 9669 || p.Database != "default_space" {
		t.Fatalf("NebulaGraph defaults=%+v err=%v", p, err)
	}
	p.ID, p.Name = 5, "NebulaGraph"
	if _, err := connections.NormalizeProfile(p); err != nil {
		t.Fatal(err)
	}
	d, ok := connections.Describe(connections.NebulaGraph)
	if !ok || d.DefaultPort != 9669 || d.ClientFamily != "nebula" || !d.Capabilities.Query || !d.Capabilities.Metadata {
		t.Fatalf("NebulaGraph descriptor=%+v registered=%v", d, ok)
	}
	parsed, err := connections.ParseURI("nebula://root@127.0.0.1:9669/default_space")
	if err != nil || parsed.Profile.Kind != connections.NebulaGraph || parsed.Profile.Database != "default_space" {
		t.Fatalf("NebulaGraph URI=%+v err=%v", parsed, err)
	}
}
