package connectioncatalog

import (
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestIoTDBProductSelectionKeepsNativeIdentity(t *testing.T) {
	s := New()
	s.search = "IoTDB"
	grid, tree := s.catalogItems("全部"), s.catalogTreeDirect()
	if len(grid) != 1 || len(tree) != 1 || grid[0].kind != connections.IoTDB || tree[0].kind != connections.IoTDB {
		t.Fatalf("IoTDB missing from chooser layouts: grid=%+v tree=%+v", grid, tree)
	}
	var selected Choice
	s.chooseCatalogEntry(tree[0], func(c Choice) { selected = c })
	if selected.Kind != connections.IoTDB {
		t.Fatalf("chooser substituted another engine: %+v", selected)
	}
}
