package dataworkspace

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestMilvusVectorTypesSharedGrid(t *testing.T) {
	if os.Getenv("NYADB_MILVUS_TYPES_IT") != "1" {
		t.Skip("owned native vector type fixture required")
	}
	raw, e := os.ReadFile(os.Getenv("NYADB_MILVUS_DEPLOYMENT_FIXTURE"))
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct{ Version string }
	if json.Unmarshal(raw, &fixture) != nil {
		t.Fatal("fixture version")
	}
	cases := []struct {
		kind, initial, updated string
		dim                    int
	}{
		{"Float16Vector", "[1,0]", "[0,1]", 2},
		{"BFloat16Vector", "[1,0]", "[0,1]", 2},
		{"BinaryVector", "[1]", "[128]", 8},
		{"SparseFloatVector", `{"0":1}`, `{"7":2}`, 0},
	}
	if fixture.Version == "2.6.6" {
		cases = append(cases, struct {
			kind, initial, updated string
			dim                    int
		}{"Int8Vector", "[1,-1]", "[-128,127]", 2})
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			label := strings.ToLower(tc.kind)
			milvusWriteSharedGridScenario(t, "typeui169_"+label, "types169-ui-"+label, tc.kind, tc.dim, tc.initial, tc.updated, tc.updated)
		})
	}
}
