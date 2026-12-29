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

func TestNativeNacosV3NamespaceAndConfigLifecycleFixture(t *testing.T) {
	if os.Getenv("NYADB_NACOS_V3_CRUD_IT") != "1" {
		t.Skip("requires explicit authenticated Nacos 3 fixture")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_NACOS_V3_CRUD_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_NACOS_V3_CRUD_PORT required")
	}
	username, password := os.Getenv("NYADB_NACOS_V3_CRUD_USERNAME"), os.Getenv("NYADB_NACOS_V3_CRUD_PASSWORD")
	if username == "" || password == "" {
		t.Fatal("NYADB_NACOS_V3_CRUD_USERNAME and NYADB_NACOS_V3_CRUD_PASSWORD required")
	}
	p, _ := connections.Defaults(connections.Nacos)
	p.ID, p.Name, p.Host, p.Port, p.Username = 908, "Nacos v3 CRUD fixture", "127.0.0.1", uint16(port), username
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	raw, err := OpenSession(ctx, p, password)
	if err != nil {
		t.Fatal("open Nacos v3 session: ", err)
	}
	s := raw.(*Session)
	defer s.Close()
	namespace := fmt.Sprintf("nyadb-v3-%d", time.Now().UnixNano())
	if err := s.CreateNamespace(ctx, namespace, "NyaDB v3", "fixture"); err != nil {
		t.Fatal("create namespace: ", err)
	}
	defer s.DeleteNamespace(context.Background(), namespace)
	namespaces, err := s.Namespaces(ctx)
	if err != nil {
		t.Fatal("list namespaces: ", err)
	}
	found := false
	for _, item := range namespaces {
		if item.ID == namespace {
			found = true
		}
	}
	if !found {
		t.Fatalf("created namespace missing from %+v", namespaces)
	}
	if err := s.UpdateNamespace(ctx, namespace, "NyaDB v3 renamed", "updated"); err != nil {
		t.Fatal("update namespace: ", err)
	}
	item := ConfigItem{DataID: fmt.Sprintf("nyadb-v3-%d", time.Now().UnixNano()), Group: "DEFAULT_GROUP", Tenant: namespace, Content: "v3: true", Type: "yaml"}
	if err := s.PublishConfig(ctx, item); err != nil {
		t.Fatal("publish config: ", err)
	}
	defer s.DeleteConfig(context.Background(), namespace, item.DataID, item.Group)
	listed, total, err := s.ListConfigs(ctx, namespace, item.DataID, 1, 20)
	if err != nil || total < 1 || len(listed) < 1 || listed[0].DataID != item.DataID {
		t.Fatalf("list config: total=%d items=%+v err=%v", total, listed, err)
	}
	got, err := s.GetConfig(ctx, namespace, item.DataID, item.Group)
	if err != nil || got.Content != item.Content {
		t.Fatalf("get config: %+v err=%v", got, err)
	}
	if err := s.DeleteConfig(ctx, namespace, item.DataID, item.Group); err != nil {
		t.Fatal("delete config: ", err)
	}
	service := fmt.Sprintf("nyadb-v3-service-%d", time.Now().UnixNano())
	if err := s.CreateService(ctx, namespace, "DEFAULT_GROUP", service, 0.3, map[string]string{"fixture": "v3"}); err != nil {
		t.Fatal("create service: ", err)
	}
	defer s.DeleteService(context.Background(), namespace, "DEFAULT_GROUP", service)
	details, err := s.GetService(ctx, namespace, "DEFAULT_GROUP", service)
	if err != nil || details.Name != service || details.Metadata["fixture"] != "v3" {
		t.Fatalf("get service: %+v err=%v", details, err)
	}
	services, total, err := s.ListServices(ctx, namespace, "DEFAULT_GROUP", service, 1, 20)
	if err != nil || total < 1 || len(services) != 1 || services[0].Name != service {
		t.Fatalf("list services: total=%d items=%+v err=%v", total, services, err)
	}
	if err := s.DeleteService(ctx, namespace, "DEFAULT_GROUP", service); err != nil {
		t.Fatal("delete service: ", err)
	}
	if err := s.DeleteNamespace(ctx, namespace); err != nil {
		t.Fatal("delete namespace: ", err)
	}
}
