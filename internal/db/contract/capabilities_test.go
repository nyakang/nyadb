package contract

import (
	"context"
	"testing"
)

func TestDataCapabilitiesRequireEveryEditToHaveAnExecutor(t *testing.T) {
	preview := func(context.Context, int64, string, string, []DataEdit) (DataMutationPlan, error) { return nil, nil }
	submit := func(context.Context, int64, string, string, DataMutationPlan) (*DataEditResult, error) {
		return nil, nil
	}
	copyPreview := func(context.Context, int64, string, string, DataKeyCopy) (DataMutationPlan, error) { return nil, nil }
	for _, tc := range []struct {
		name    string
		runtime DataRuntime
		want    bool
	}{
		{"complete", DataRuntime{PreviewEdits: preview, SubmitEdits: submit, PreviewEditKinds: []string{"insert", "update", "delete"}}, true},
		{"partial", DataRuntime{PreviewEdits: preview, SubmitEdits: submit, PreviewEditKinds: []string{"insert", "delete"}}, false},
		{"only-update", DataRuntime{PreviewEdits: preview, SubmitEdits: submit, EditKinds: []string{"update"}, PreviewEditKinds: []string{"update"}}, true},
		{"explicit-replace", DataRuntime{PreviewEdits: preview, SubmitEdits: submit, EditKinds: []string{"replace"}, PreviewEditKinds: []string{"replace"}}, true},
		{"replace-without-confirmation", DataRuntime{PreviewEdits: preview, SubmitEdits: submit, EditKinds: []string{"replace"}, PreviewEditKinds: []string{"update"}}, false},
		{"empty", DataRuntime{PreviewEdits: preview, SubmitEdits: submit, EditKinds: []string{}, PreviewEditKinds: []string{"update"}}, false},
		{"missing-submit", DataRuntime{PreviewEdits: preview, PreviewEditKinds: []string{"insert", "update", "delete"}}, false},
		{"missing-preview", DataRuntime{SubmitEdits: submit, PreviewEditKinds: []string{"insert", "update", "delete"}}, false},
		{"copy-only", DataRuntime{PreviewKeyCopy: copyPreview, SubmitEdits: submit, EditKinds: []string{"copy"}}, true},
		{"copy-missing", DataRuntime{PreviewEdits: preview, SubmitEdits: submit, EditKinds: []string{"copy"}, PreviewEditKinds: []string{"copy"}}, false},
		{"unknown-kind", DataRuntime{PreviewEdits: preview, SubmitEdits: submit, EditKinds: []string{"foreign"}, PreviewEditKinds: []string{"foreign"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := tc.runtime
			r.Capabilities.EditableTables = true
			if HasDataWriteExecutor(r) != tc.want || BoundDataCapabilities(r).EditableTables != tc.want {
				t.Fatal("partial confirmation path advertised editing")
			}
			r.Capabilities.EditableTables = false
			if BoundDataCapabilities(r).EditableTables {
				t.Fatal("executor bypassed original capability")
			}
			r.Capabilities.EditableTables = true
			r.AsyncWrites = true
			if BoundDataCapabilities(r).EditableTables {
				t.Fatal("async admission bypassed verifier")
			}
		})
	}
}

func TestBoundDataCountObservationPreservesCapability(t *testing.T) {
	r := DataRuntime{Capabilities: Capabilities{Count: true}, CountObservation: func(context.Context, int64, string, string) (*DataCount, error) { return &DataCount{Value: 7}, nil }}
	if !BoundDataCapabilities(r).Count {
		t.Fatal("native count observation capability hidden")
	}
	r.Capabilities.Count = false
	if BoundDataCapabilities(r).Count {
		t.Fatal("count executor broadened product capability")
	}
	r.Capabilities.Count = true
	r.CountObservation = nil
	if BoundDataCapabilities(r).Count {
		t.Fatal("missing count executor advertised")
	}
}
