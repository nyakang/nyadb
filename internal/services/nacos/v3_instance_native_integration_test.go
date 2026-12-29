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

func TestNativeNacosV3AuthenticatedInstanceLifecycleFixture(t *testing.T) {
	if os.Getenv("NYADB_NACOS_V3_INSTANCE_IT") != "1" {
		t.Skip("requires an authenticated disposable Nacos 3 fixture")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_NACOS_V3_INSTANCE_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_NACOS_V3_INSTANCE_PORT required")
	}
	username, password := os.Getenv("NYADB_NACOS_V3_INSTANCE_USERNAME"), os.Getenv("NYADB_NACOS_V3_INSTANCE_PASSWORD")
	if username == "" || password == "" {
		t.Fatal("NYADB_NACOS_V3_INSTANCE_USERNAME and NYADB_NACOS_V3_INSTANCE_PASSWORD required")
	}
	p, err := connections.Defaults(connections.Nacos)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port, p.Username = 923, "Nacos v3 instance fixture", "127.0.0.1", uint16(port), username
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	session, err := OpenSession(ctx, p, password)
	if err != nil {
		t.Fatal("open Nacos v3 session: ", err)
	}
	s := session.(*Session)
	defer s.Close()
	service := fmt.Sprintf("nyadb-v3-instance-%d", time.Now().UnixNano())
	if err := s.RegisterInstance(ctx, "", "DEFAULT_GROUP", service, "127.0.0.1", 20001, map[string]string{"source": "nyadb-v3"}); err != nil {
		t.Fatal("register instance: ", err)
	}
	defer s.DeregisterInstance(context.Background(), "", "DEFAULT_GROUP", service, "127.0.0.1", 20001)
	instances, err := s.ListInstances(ctx, "", "DEFAULT_GROUP", service, false)
	if err != nil || len(instances) != 1 || instances[0].IP != "127.0.0.1" {
		t.Fatalf("registered instance: %+v %v", instances, err)
	}
	if err := s.UpdateInstance(ctx, "", "DEFAULT_GROUP", service, "127.0.0.1", 20001, 0.5, true, true, "DEFAULT", map[string]string{"source": "updated"}); err != nil {
		t.Fatal("update instance: ", err)
	}
	// Nacos persists the instance metadata asynchronously. Poll the real
	// catalog instead of asserting against its short-lived pre-update cache.
	var updated bool
	for attempt := 0; attempt < 50; attempt++ {
		instances, err = s.ListInstances(ctx, "", "DEFAULT_GROUP", service, false)
		if err == nil && len(instances) == 1 && instances[0].Weight == 0.5 && instances[0].Metadata["source"] == "updated" {
			updated = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !updated {
		t.Fatalf("updated instance: %+v %v", instances, err)
	}
	if err := s.DeregisterInstance(ctx, "", "DEFAULT_GROUP", service, "127.0.0.1", 20001); err != nil {
		t.Fatal("deregister instance: ", err)
	}
	for attempt := 0; attempt < 50; attempt++ {
		instances, err = s.ListInstances(ctx, "", "DEFAULT_GROUP", service, false)
		if err == nil && len(instances) == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("deregistered instance remained: %+v %v", instances, err)
}
