package nacos

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestNativeNacosHealthHandshakeAndRecoveryFixture(t *testing.T) {
	if os.Getenv("NYADB_NACOS_IT") != "1" {
		t.Skip("requires explicit disposable Nacos server")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_NACOS_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_NACOS_PORT required")
	}
	p, _ := connections.Defaults(connections.Nacos)
	p.ID = 902
	p.Name = "Nacos fixture"
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	s, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	if s.ProfileID() != p.ID || s.Capabilities().Metadata || s.Capabilities().Query {
		t.Fatal("Nacos advertised unsupported SQL metadata capabilities")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal("close must be idempotent: ", err)
	}
	recovered, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal("explicit recovery failed: ", err)
	}
	_ = recovered.Close()
}

func TestNativeNacosAuthenticatedConfigFixture(t *testing.T) {
	if os.Getenv("NYADB_NACOS_AUTH_IT") != "1" {
		t.Skip("requires explicit disposable authenticated Nacos server")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_NACOS_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_NACOS_PORT required")
	}
	username := os.Getenv("NYADB_NACOS_USERNAME")
	password := os.Getenv("NYADB_NACOS_PASSWORD")
	if username == "" || password == "" {
		t.Fatal("NYADB_NACOS_USERNAME and NYADB_NACOS_PASSWORD required")
	}
	p, _ := connections.Defaults(connections.Nacos)
	p.ID = 904
	p.Name = "Nacos authenticated fixture"
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
	p.Username = username
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := OpenSession(ctx, p, "wrong-password"); err == nil {
		t.Fatal("invalid Nacos password unexpectedly connected")
	}
	raw, err := OpenSession(ctx, p, password)
	if err != nil {
		t.Fatal("authenticated Nacos connection failed: ", err)
	}
	s := raw.(*Session)
	defer s.Close()
	item := ConfigItem{DataID: fmt.Sprintf("nyadb-auth-%d", time.Now().UnixNano()), Group: "DEFAULT_GROUP", Content: "authenticated: true", Type: "yaml"}
	if err := s.PublishConfig(ctx, item); err != nil {
		t.Fatal("authenticated config publish failed: ", err)
	}
	defer s.DeleteConfig(context.Background(), "", item.DataID, item.Group)
	got, err := s.GetConfig(ctx, "", item.DataID, item.Group)
	if err != nil || got.Content != item.Content {
		t.Fatalf("authenticated config read: %+v %v", got, err)
	}
}

func TestNativeNacosAuthenticatedNamespaceFilteringFixture(t *testing.T) {
	if os.Getenv("NYADB_NACOS_AUTH_NAMESPACE_IT") != "1" {
		t.Skip("requires explicit disposable authenticated Nacos namespace fixture")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_NACOS_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_NACOS_PORT required")
	}
	username := os.Getenv("NYADB_NACOS_USERNAME")
	password := os.Getenv("NYADB_NACOS_PASSWORD")
	namespaceID := os.Getenv("NYADB_NACOS_NAMESPACE")
	if username == "" || password == "" || namespaceID == "" {
		t.Fatal("NYADB_NACOS_USERNAME, NYADB_NACOS_PASSWORD and NYADB_NACOS_NAMESPACE required")
	}
	p, _ := connections.Defaults(connections.Nacos)
	p.ID = 905
	p.Name = "Nacos namespace access fixture"
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
	p.Username = username
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	raw, err := OpenSession(ctx, p, password)
	if err != nil {
		t.Fatal("authenticated Nacos connection failed: ", err)
	}
	s := raw.(*Session)
	defer s.Close()
	namespaces, err := s.Namespaces(ctx)
	if err != nil {
		t.Fatal("authorized namespace enumeration failed: ", err)
	}
	found := false
	public := false
	for _, namespace := range namespaces {
		if namespace.ID == namespaceID {
			found = true
		}
		if namespace.ID == "" {
			public = true
		}
	}
	if !found || public {
		t.Fatalf("namespace authorization filtering mismatch: namespace=%q public=%t result=%+v", namespaceID, public, namespaces)
	}
}
