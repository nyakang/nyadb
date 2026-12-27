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
