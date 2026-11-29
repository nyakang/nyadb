package dbruntime_test

import (
	"context"
	"errors"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
)

type exportStreamHandle struct {
	mutationHandle
	stream func(context.Context, contract.DataExportRequest, func(contract.DataExportRecord) error) error
}

func (h *exportStreamHandle) DataRuntime() contract.DataRuntime {
	r := h.mutationHandle.DataRuntime()
	r.ExportStream = h.stream
	return r
}

func TestDataExportStreamBindsSelectionAndOriginalGeneration(t *testing.T) {
	m := dbruntime.New()
	defer m.Close()
	calls := 0
	h := &exportStreamHandle{mutationHandle: mutationHandle{handle: handle{id: 1, caps: contract.Capabilities{Export: true}}}}
	var next func()
	h.stream = func(_ context.Context, r contract.DataExportRequest, sink func(contract.DataExportRecord) error) error {
		calls++
		if next != nil {
			next()
		}
		if r.Fields[0] != "ID" || *r.Rows[0].Fingerprints[0] != "original" {
			t.Fatal("export accepted mutable caller evidence")
		}
		return sink(contract.DataExportRecord{SQL: "original"})
	}
	m.Register(connections.SQLite, dbruntime.ProviderFunc(func(context.Context, connections.Profile, string) (contract.Session, error) { return h, nil }))
	ctx := context.Background()
	if _, e := m.ConnectSession(ctx, profile(1), ""); e != nil {
		t.Fatal(e)
	}
	runtime := m.Data(1)
	o := h.Namespace("main").Object("table", "owned")
	fp := "original"
	request := contract.DataExportRequest{Object: o, Fields: []string{"ID"}, Rows: []*contract.RowSnapshot{{Ref: contract.RowRef{Object: o}, Fingerprints: []*string{&fp}}}}
	emitted := 0
	sink := func(contract.DataExportRecord) error { emitted++; return nil }
	for _, change := range []func(*contract.DataExportRequest){func(r *contract.DataExportRequest) { r.Object.ProfileID = 2 }, func(r *contract.DataExportRequest) { r.Object.Schema = "foreign" }, func(r *contract.DataExportRequest) { r.Rows[0].Ref.Object.Name = "foreign" }, func(r *contract.DataExportRequest) { r.Rows = []*contract.RowSnapshot{} }, func(r *contract.DataExportRequest) { r.Rows = []*contract.RowSnapshot{nil} }} {
		bad := request.Clone()
		change(&bad)
		if e := runtime.ExportStream(ctx, bad, sink); !errors.Is(e, connections.ErrInvalid) || calls != 0 {
			t.Fatal("foreign export dispatched", e, calls)
		}
	}
	next = func() { request.Fields[0] = "later"; fp = "later" }
	if e := runtime.ExportStream(ctx, request, sink); e != nil || emitted != 1 {
		t.Fatal("original captured export", e, emitted)
	}
	request.Fields[0] = "ID"
	fp = "original"
	next = func() { m.Disconnect(1) }
	if e := runtime.ExportStream(ctx, request, sink); !errors.Is(e, contract.ErrRevoked) || emitted != 1 {
		t.Fatal("retired original emitted", e, emitted)
	}
	if e := runtime.ExportStream(ctx, request, sink); !errors.Is(e, contract.ErrRevoked) || calls != 2 {
		t.Fatal("retired export redispatched", e, calls)
	}
}
