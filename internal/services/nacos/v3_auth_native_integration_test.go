package nacos

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestNativeNacosV3LoginFallbackFixture(t *testing.T) {
	if os.Getenv("NYADB_NACOS_V3_AUTH_IT") != "1" {
		t.Skip("requires explicit disposable authenticated Nacos 3 fixture")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_NACOS_V3_AUTH_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_NACOS_V3_AUTH_PORT required")
	}
	username := os.Getenv("NYADB_NACOS_V3_AUTH_USERNAME")
	password := os.Getenv("NYADB_NACOS_V3_AUTH_PASSWORD")
	if username == "" || password == "" {
		t.Fatal("NYADB_NACOS_V3_AUTH_USERNAME and NYADB_NACOS_V3_AUTH_PASSWORD required")
	}
	p, _ := connections.Defaults(connections.Nacos)
	p.ID = 907
	p.Name = "Nacos v3 auth fixture"
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
	p.Username = username
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := OpenSession(ctx, p, "wrong-password"); err == nil {
		t.Fatal("invalid Nacos 3 password unexpectedly connected")
	}
	raw, err := OpenSession(ctx, p, password)
	if err != nil {
		t.Fatal("Nacos 3 authenticated connection failed: ", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal("Nacos 3 authenticated close failed: ", err)
	}
}
