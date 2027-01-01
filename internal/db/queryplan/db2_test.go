package queryplan

import (
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestDb2EstimatedPlanStreams(t *testing.T) {
	if sql, err := Build("db2", "VALUES 1; -- trailing"); err != nil || sql != "EXPLAIN PLAN FOR VALUES 1" {
		t.Fatal(sql, err)
	}
	if _, err := Build("db2", "VALUES 1; DELETE FROM t"); err == nil {
		t.Fatal("multiple statements accepted")
	}
	const plan = `{"databaseType":"db2","version":1,
	"operators":[{"id":"2","type":"IXSCAN","totalCost":"NaN"},{"id":"1","type":"RETURN","totalCost":"6.3"}],
	"streams":[{"sourceType":"D","targetType":"O","targetId":"2","objectName":"IDX","objectSchema":"APP","rowCount":"55"},
	           {"sourceType":"O","targetType":"O","sourceId":"2","targetId":"1","rowCount":"3.5"}],
	"predicates":[{"operatorId":"2","howApplied":"START","text":"ID = 1"}]}`
	raw := func(text string) contract.SQLResult {
		return contract.SQLResult{Sets: []contract.ResultSet{{Rows: [][]contract.Cell{{{Kind: contract.Text, Text: text}}}}}}
	}
	p, err := Parse("db2", raw(plan))
	if err != nil || len(p.Nodes) != 1 || len(p.Nodes[0].Children) != 1 {
		t.Fatal(p, err)
	}
	root, scan := p.Nodes[0], p.Nodes[0].Children[0]
	if root.Label != "RETURN" || *root.Cost != 6.3 || root.Rows != nil || scan.Label != "IXSCAN" || scan.Cost != nil || *scan.Rows != 3.5 || scan.Detail != "APP.IDX\nSTART ID = 1" {
		t.Fatal("incorrect plan", root)
	}
	for _, pair := range [][2]string{
		{`"id":"2"`, `"id":"1"`},
		{`"sourceId":"2"`, `"sourceId":"1"`},
		{`"targetId":"1"`, `"targetId":"3"`},
		{`"operatorId":"2"`, `"operatorId":"9"`},
		{`"sourceType":"O"`, `"sourceType":"D"`},
		{`"sourceType":"D"`, `"sourceType":"O","sourceId":"2"`},
		{`"version":1`, `"version":2`},
	} {
		r := raw(strings.Replace(plan, pair[0], pair[1], 1))
		if _, err := Parse("db2", r); err == nil {
			t.Errorf("accepted incomplete or ambiguous plan %v", pair)
		}
	}
	r := raw(plan)
	r.Sets[0].Rows[0][0].Truncated = true
	if _, err := Parse("db2", r); err == nil {
		t.Fatal("accepted truncated plan")
	}
}
