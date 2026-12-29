package clickhouse

import (
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestClickHouseTLSConfigUsesProfileCAAndServerName(t *testing.T) {
	p, err := connections.Defaults(connections.ClickHouse)
	if err != nil {
		t.Fatal(err)
	}
	p.TLSMode = "require"
	p.ClickHouseOptions.ServerName = "clickhouse.example"
	cfg, err := clickHouseTLSConfig(p)
	if err != nil || cfg == nil || cfg.ServerName != "clickhouse.example" || cfg.InsecureSkipVerify {
		t.Fatalf("ClickHouse TLS defaults changed: cfg=%+v err=%v", cfg, err)
	}
	p.ClickHouseOptions.InsecureSkipVerify = true
	cfg, err = clickHouseTLSConfig(p)
	if err != nil || cfg == nil || !cfg.InsecureSkipVerify {
		t.Fatalf("explicit ClickHouse certificate bypass was not applied: cfg=%+v err=%v", cfg, err)
	}
}
