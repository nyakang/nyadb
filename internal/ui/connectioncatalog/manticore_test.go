package connectioncatalog

import (
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestManticoreProductSelectionSurvivesGridTreeFiltersAndRecents(t *testing.T) {
	s := New()
	s.search = "Manticore Search"
	s.engineFilters = map[string]bool{"Manticore Search": true}
	grid, tree := s.catalogItems("全部"), s.catalogTreeDirect()
	if len(grid) != 1 || len(tree) != 1 || grid[0].kind != connections.ManticoreSearch || tree[0].kind != connections.ManticoreSearch {
		t.Fatal("native product missing from chooser layouts")
	}
	var selected Choice
	s.chooseCatalogEntry(tree[0], func(c Choice) { selected = c })
	s.RecordRecent(selected.Name)
	if selected.Kind != connections.ManticoreSearch || len(s.catalogRecents()) != 1 {
		t.Fatal("native product identity lost")
	}
	s.engineFilters = map[string]bool{"PostgreSQL": true}
	if len(s.catalogItems("全部")) != 0 || len(s.catalogTreeDirect()) != 0 {
		t.Fatal("transport family substituted for product identity")
	}
}
