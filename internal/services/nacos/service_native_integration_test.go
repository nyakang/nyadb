package nacos

import (
	"context"
	"fmt"
	"github.com/nyakang/nyadb/internal/services/connections"
	"os"
	"strconv"
	"testing"
	"time"
)

func TestNativeNacosServiceAndInstanceLifecycleFixture(t *testing.T) {
	if os.Getenv("NYADB_NACOS_IT") != "1" {
		t.Skip("requires explicit disposable Nacos server")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_NACOS_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_NACOS_PORT required")
	}
	p, _ := connections.Defaults(connections.Nacos)
	p.ID = 904
	p.Name = "Nacos fixture"
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	raw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	s := raw.(*Session)
	defer s.Close()
	service := fmt.Sprintf("nyadb-service-%d", time.Now().UnixNano())
	if err := s.RegisterInstance(ctx, "", "DEFAULT_GROUP", service, "127.0.0.1", 19999, map[string]string{"source": "nyadb"}); err != nil {
		t.Fatal("register instance: ", err)
	}
	defer s.DeregisterInstance(context.Background(), "", "DEFAULT_GROUP", service, "127.0.0.1", 19999)
	services, _, err := s.ListServices(ctx, "", "DEFAULT_GROUP", service, 1, 10)
	if err != nil || len(services) == 0 {
		t.Fatalf("service list: %+v %v", services, err)
	}
	instances, err := s.ListInstances(ctx, "", "DEFAULT_GROUP", service, false)
	if err != nil || len(instances) == 0 || instances[0].IP != "127.0.0.1" {
		t.Fatalf("instance list: %+v %v", instances, err)
	}
	if err := s.DeregisterInstance(ctx, "", "DEFAULT_GROUP", service, "127.0.0.1", 19999); err != nil {
		t.Fatal("deregister instance: ", err)
	}
}

func TestNativeNacosServiceDefinitionAndInstanceUpdateFixture(t *testing.T) {
	if os.Getenv("NYADB_NACOS_IT") != "1" {
		t.Skip("requires explicit disposable Nacos server")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_NACOS_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_NACOS_PORT required")
	}
	p, _ := connections.Defaults(connections.Nacos)
	p.ID = 905
	p.Name, p.Host, p.Port = "Nacos service definition IT", "127.0.0.1", uint16(port)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	raw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	s := raw.(*Session)
	defer s.Close()
	service := fmt.Sprintf("nyadb-definition-%d", time.Now().UnixNano())
	if err := s.CreateService(ctx, "", "DEFAULT_GROUP", service, 0.7, map[string]string{"owner": "nyadb"}); err != nil {
		t.Fatal("create service: ", err)
	}
	defer s.DeleteService(context.Background(), "", "DEFAULT_GROUP", service)
	definition, err := s.GetService(ctx, "", "DEFAULT_GROUP", service)
	if err != nil || definition.Name != service || definition.ProtectThreshold != 0.7 || definition.Metadata["owner"] != "nyadb" {
		t.Fatalf("created definition: %+v %v", definition, err)
	}
	if err := s.UpdateService(ctx, "", "DEFAULT_GROUP", service, 0.3, map[string]string{"owner": "updated"}); err != nil {
		t.Fatal("update service: ", err)
	}
	definition, err = s.GetService(ctx, "", "DEFAULT_GROUP", service)
	if err != nil || definition.ProtectThreshold != 0.3 || definition.Metadata["owner"] != "updated" {
		t.Fatalf("updated definition: %+v %v", definition, err)
	}
	if err := s.RegisterInstance(ctx, "", "DEFAULT_GROUP", service, "127.0.0.1", 19998, map[string]string{"zone": "test"}); err != nil {
		t.Fatal("register instance: ", err)
	}
	defer s.DeregisterInstance(context.Background(), "", "DEFAULT_GROUP", service, "127.0.0.1", 19998)
	if err := s.UpdateInstance(ctx, "", "DEFAULT_GROUP", service, "127.0.0.1", 19998, 0.5, true, true, "DEFAULT", map[string]string{"zone": "updated"}); err != nil {
		t.Fatal("update instance: ", err)
	}
	instances, err := s.ListInstances(ctx, "", "DEFAULT_GROUP", service, false)
	if err != nil || len(instances) != 1 || instances[0].Weight != 0.5 || !instances[0].Enabled || !instances[0].Healthy || instances[0].Metadata["zone"] != "updated" {
		t.Fatalf("updated instances: %+v %v", instances, err)
	}
	if err := s.DeregisterInstance(ctx, "", "DEFAULT_GROUP", service, "127.0.0.1", 19998); err != nil {
		t.Fatal("deregister instance: ", err)
	}
	if err := s.DeleteService(ctx, "", "DEFAULT_GROUP", service); err != nil {
		t.Fatal("delete service: ", err)
	}
}
