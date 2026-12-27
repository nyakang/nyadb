package nacos

import (
	"context"
	"github.com/nyakang/nyadb/internal/services/connections"
	"os"
	"strconv"
	"testing"
	"time"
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
