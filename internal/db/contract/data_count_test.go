package contract

import (
	"context"
	"testing"
)

func TestFilteredCountRequestOwnsNestedFiltersAndRequiresExecutors(t *testing.T) {
	r := DataCountRequest{Filters: []DataFilterRule{{Column: "pk", Value: "original"}}, Condition: AndFilters([]DataFilterRule{{Column: "sk", Value: "2"}})}
	copy := r.Clone()
	copy.Filters[0].Value = "changed"
	copy.Condition.Children[0].Rule.Value = "3"
	if r.Filters[0].Value != "original" || r.Condition.Children[0].Rule.Value != "2" {
		t.Fatal("count request aliases original filters")
	}
	for _, mode := range []string{"neither", "prepare", "execute", "both"} {
		runtime := DataRuntime{Capabilities: Capabilities{Count: true}}
		if mode == "prepare" || mode == "both" {
			runtime.CountRequest = func(DataOptions) (DataCountRequest, error) { return r, nil }
		}
		if mode == "execute" || mode == "both" {
			runtime.FilteredCount = countTestExecutor
		}
		if BoundDataCapabilities(runtime).Count != (mode == "both") {
			t.Fatal("incomplete count feature advertised", mode)
		}
	}
}

func countTestExecutor(context.Context, int64, string, string, DataCountRequest) (*DataFilteredCount, error) {
	return nil, nil
}
