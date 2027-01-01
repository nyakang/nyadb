package sqltext

import (
	"strings"
	"testing"
)

func TestDB2ExplainQuery(t *testing.T) {
	for _, query := range []string{
		`SELECT "a"";b", 'a'';b' FROM t`,
		"/* nested /* ; */ */ with x as (values 1) select * from x",
		"-- ;\nVaLuEs 'a;--'",
	} {
		got, err := DB2ExplainQuery("  " + query + " ; /* ; */ -- trailing")
		if got != query || err != nil {
			t.Errorf("query changed: %q %v", got, err)
		}
	}
	for _, bad := range []string{"", "-- SELECT", "SELECTED 1", "VALUES 1;;", "/* a */ DELETE FROM t",
		"WITH x AS (VALUES 1) SELECT * FROM x; -- comment\nVALUES 2", "VALUES 'abc", "SELECT \"",
		"VALUES 1; /* /* */", "VALUES 1\x00", "SELECT \xff", "VALUES " + strings.Repeat(" ", 8<<20)} {
		if _, err := DB2ExplainQuery(bad); err == nil {
			t.Errorf("accepted %q", bad[:min(len(bad), 50)])
		}
	}
}
