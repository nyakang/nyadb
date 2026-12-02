package dataworkspace

import (
	"os"
	"strings"
	"testing"
)

type milvusGeneratedScenario struct {
	arrayType, initialArray, updatedArray, autoID string
	bm25                                          bool
}

func TestMilvusGeneratedSharedGrid(t *testing.T) {
	if os.Getenv("NYADB_MILVUS_GENERATED_IT") != "1" {
		t.Skip("owned native generated fixture required")
	}
	for _, tc := range []milvusGeneratedScenario{
		{arrayType: "Bool", initialArray: "[true,false]", updatedArray: "[false,true]"},
		{arrayType: "Int8", initialArray: "[-128,127]", updatedArray: "[127,-128]"},
		{arrayType: "Int16", initialArray: "[-32768,32767]", updatedArray: "[32767,-32768]"},
		{arrayType: "Int32", initialArray: "[-2147483648,2147483647]", updatedArray: "[2147483647,-2147483648]"},
		{arrayType: "Int64", initialArray: "[9007199254740993,-1]", updatedArray: "[-9007199254740993,9007199254740993]"},
		{arrayType: "Float", initialArray: "[0.125,-0.5]", updatedArray: "[0.5,-0.125]"},
		{arrayType: "Double", initialArray: "[0.125,-0.5]", updatedArray: "[0.5,-0.125]"},
		{arrayType: "VarChar", initialArray: `["quote\"猫","next"]`, updatedArray: `["猫😀","last"]`},
		{autoID: "Int64"}, {autoID: "VarChar"}, {bm25: true},
	} {
		name := strings.ToLower(tc.arrayType)
		if tc.autoID != "" {
			name = "autoid" + strings.ToLower(tc.autoID)
		}
		if tc.bm25 {
			name = "bm25"
		}
		t.Run(name, func(t *testing.T) {
			milvusWriteSharedGridScenario(t, "genui170_"+name, "generated170-ui-"+name, "FloatVector", 2, "[1,0]", "[0,1]", "[1,0]", tc)
		})
	}
}
