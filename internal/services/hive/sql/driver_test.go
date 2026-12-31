package hivesql

import (
	"database/sql/driver"
	"testing"
)

func TestParseDSNAndSubstitute(t *testing.T) {
	cfg, err := parseDSN("hive://host.example:10001/analytics?user=alice&auth=NONE&tls=yes&tls_insecure_skip_verify=true&fetch_size=200")
	if err != nil || cfg.host != "host.example" || cfg.port != 10001 || cfg.database != "analytics" || !cfg.tlsEnabled || !cfg.tlsSkipVerify || cfg.fetchSize != 200 {
		t.Fatalf("config=%+v err=%v", cfg, err)
	}
	query := cfg.substituteNamed("SELECT * FROM t WHERE id=? AND name=?", []driver.NamedValue{{Ordinal: 1, Value: int64(7)}, {Ordinal: 2, Value: "O'Reilly"}})
	if query != "SELECT * FROM t WHERE id=7 AND name=decode(unhex('4F275265696C6C79'),'UTF-8')" {
		t.Fatalf("query=%q", query)
	}
}
