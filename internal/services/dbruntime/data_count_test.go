package dbruntime_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
)

type countDocumentHandle struct {
	handle
	runtime contract.DataRuntime
}

func (h *countDocumentHandle) Namespace(db string) contract.NamespaceRef {
	return contract.NamespaceRef{ProfileID: h.id, Catalog: db}
}
func (h *countDocumentHandle) DataDocumentCapabilities() contract.Capabilities {
	return h.runtime.Capabilities
}
func (h *countDocumentHandle) ReserveDataDocument(contract.ObjectRef) (contract.DataDocumentLease, error) {
	return &countDocumentLease{runtime: h.runtime}, nil
}

type countDocumentLease struct{ runtime contract.DataRuntime }

func (l *countDocumentLease) Runtime() contract.DataRuntime { return l.runtime }
func (l *countDocumentLease) Close() error                  { return nil }

func TestDataDocumentFilteredCountKeepsOriginalScopeAndGeneration(t *testing.T) {
	for _, mode := range []string{"valid", "foreign_profile", "foreign_catalog", "foreign_table", "missing_object", "disabled", "wrong_result", "negative", "nil_result", "replacement_before", "replacement_during", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			m := dbruntime.New()
			defer m.Close()
			calls := 0
			var during func()
			cap := contract.Capabilities{Documents: true, Count: mode != "disabled"}
			runtime := contract.DataRuntime{Capabilities: cap, CountRequest: func(o contract.DataOptions) (contract.DataCountRequest, error) {
				return contract.DataCountRequest{Object: o.Object}, nil
			}}
			runtime.FilteredCount = func(ctx context.Context, id int64, db, table string, r contract.DataCountRequest) (*contract.DataFilteredCount, error) {
				calls++
				if id != 1 || db != "cluster" || table != "docs" {
					t.Fatal("request rebound")
				}
				if during != nil {
					during()
				}
				v := &contract.DataFilteredCount{Request: r.Clone(), Count: contract.DataCount{Value: 3, NativeJSON: `{"original":true}`}}
				r.Filters[0].Value = "provider mutation"
				r.Condition.Children[0].Rule.Value = "provider mutation"
				switch mode {
				case "wrong_result":
					v.Request.Object.Name = "foreign"
				case "negative":
					v.Count.Value = -1
				case "nil_result":
					return nil, nil
				}
				return v, nil
			}
			m.Register(connections.Elasticsearch, dbruntime.ProviderFunc(func(_ context.Context, p connections.Profile, _ string) (contract.Session, error) {
				return &countDocumentHandle{handle: handle{id: p.ID, caps: cap}, runtime: runtime}, nil
			}))
			profile, _ := connections.Defaults(connections.Elasticsearch)
			profile.ID = 1
			profile.Name = "count scope"
			connect := func() {
				t.Helper()
				if _, e := m.ConnectSession(t.Context(), profile, ""); e != nil {
					t.Fatal(e)
				}
			}
			connect()
			object := m.Namespace(1, "cluster").Object("index", "docs")
			l, e := m.Data(1).ReserveDocument(object)
			if e != nil {
				t.Fatal(e)
			}
			defer l.Close()
			bound := l.Runtime()
			request := contract.DataCountRequest{Object: object, Filters: []contract.DataFilterRule{{Column: "pk", Value: "original"}}, Condition: contract.AndFilters([]contract.DataFilterRule{{Column: "sk", Value: "2"}})}
			switch mode {
			case "foreign_profile":
				request.Object.ProfileID = 2
			case "foreign_catalog":
				request.Object.Catalog = "foreign"
			case "foreign_table":
				request.Object.Name = "foreign"
			case "missing_object":
				request.Object = contract.ObjectRef{}
			case "replacement_before":
				connect()
			case "replacement_during":
				during = connect
			}
			before := request.Clone()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if mode == "canceled" {
				during = cancel
			}
			got, e := bound.FilteredCount(ctx, 1, "cluster", "docs", request)
			if !reflect.DeepEqual(request, before) {
				t.Fatal("provider mutated caller scope")
			}
			if mode == "valid" {
				if e != nil || got == nil || got.Count.Value != 3 || !reflect.DeepEqual(got.Request, request) {
					t.Fatal("valid count", got, e)
				}
				return
			}
			if e == nil || got != nil {
				t.Fatal("invalid or revoked observation accepted", mode, got, e)
			}
			if mode == "replacement_before" || mode == "replacement_during" {
				if !errors.Is(e, contract.ErrRevoked) {
					t.Fatal("lost generation guard", e)
				}
			}
			switch mode {
			case "foreign_profile", "foreign_catalog", "foreign_table", "missing_object", "disabled", "replacement_before":
				if calls != 0 {
					t.Fatal("rejected count reached provider")
				}
			}
		})
	}
}
