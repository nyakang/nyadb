package nacos

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
)

// TestNativeNacosV3HistoryFallbackFixture requires a disposable Nacos 3
// server with the v1 console compatibility switch disabled. The proxy port
// must inject the configured server-identity header so the v3 Admin API can be
// exercised without storing cluster credentials in the profile.
func TestNativeNacosV3HistoryFallbackFixture(t *testing.T) {
	if os.Getenv("NYADB_NACOS_V3_IT") != "1" {
		t.Skip("requires explicit disposable Nacos 3 fixture and identity proxy")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_NACOS_V3_PROXY_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_NACOS_V3_PROXY_PORT required")
	}
	dataID := os.Getenv("NYADB_NACOS_V3_DATA_ID")
	if dataID == "" {
		t.Fatal("NYADB_NACOS_V3_DATA_ID required")
	}
	p, _ := connections.Defaults(connections.Nacos)
	p.ID = 906
	p.Name = "Nacos v3 history fixture"
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	raw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal("Nacos v3 connection failed: ", err)
	}
	s := raw.(*Session)
	defer s.Close()
	history, err := s.ListConfigHistory(ctx, "", dataID, "DEFAULT_GROUP", 1, 20)
	if err != nil || len(history) == 0 || history[0].DataID != dataID {
		t.Fatalf("Nacos v3 history fallback: %+v %v", history, err)
	}
}
