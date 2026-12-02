package milvus

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestMilvusVectorNativeDataSelector(t *testing.T) {
	f := deployment(t)
	if os.Getenv("NYADB_MILVUS_VECTOR_IT") != "1" {
		t.Skip("owned native vector fixture required")
	}
	target := f.Targets[0]
	session := scopedSession(t, 167, f.config(target.Mode, target.Endpoint), f.Password)
	ctx := context.Background()
	reserve := func(db, name string) (contract.DataRuntime, contract.ObjectRef) {
		t.Helper()
		object := session.Namespace(db).Object("table", name)
		l, e := session.ReserveDataDocument(object)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { l.Close() })
		return l.Runtime(), object
	}
	options := func(object contract.ObjectRef, raw string) contract.DataOptions {
		return contract.DataOptions{Object: object, Limit: 1, FilterColumn: "_milvus_request", FilterMode: "milvus_native", FilterValue: raw}
	}
	for _, metric := range []string{"cosine", "ip", "l2"} {
		t.Run(metric, func(t *testing.T) {
			runtime, object := reserve("vector167", "metric_"+metric)
			if runtime.Selector.Dialect != "milvus" || runtime.Selector.Validate == nil {
				t.Fatal("native selector absent")
			}
			browse := options(object, `{"filter":"id == 9007199254740993"}`)
			page, e := runtime.AdvancedLoader(ctx, 167, "vector167", object.Name, browse)
			if e != nil || len(page.Rows) != 1 || len(page.RowRefs) != 1 {
				t.Fatal("native filter", e)
			}
			distance := slices.Index(page.Columns, "distance")
			if distance < 0 || page.Rows[0][distance].Text != "12345" {
				t.Fatal("entity distance was replaced")
			}
			complete, e := runtime.RowReader(ctx, 167, "vector167", object.Name, *page.RowRefs[0])
			if e != nil || complete.Values["distance"].Text != "12345" {
				t.Fatal("original filtered entity", e)
			}
			raw := `{"data":[[1,0]],"limit":2}`
			selected := options(object, raw)
			if e := runtime.Selector.Validate(raw); e != nil {
				t.Fatal(e)
			}
			first, e := runtime.AdvancedLoader(ctx, 167, "vector167", object.Name, selected)
			if e != nil || len(first.Rows) != 1 || !first.HasMore || len(first.RowRefs) != 0 || len(first.RowSnapshots) != 0 || first.Search != nil {
				t.Fatal("native search observation", e)
			}
			key, score := slices.Index(first.Columns, "id"), slices.Index(first.Columns, "distance")
			want := "1"
			if metric == "l2" {
				want = "0"
			}
			if first.Rows[0][key].Text != "9007199254740993" || first.Rows[0][score].Text != want || first.ColumnMetadata[score].Key != "" || first.ColumnMetadata[score].Type != "search score" {
				t.Fatal("native score conflated with entity")
			}
			selected.Offset = 1
			second, e := runtime.AdvancedLoader(ctx, 167, "vector167", object.Name, selected)
			if e != nil || len(second.Rows) != 1 || second.HasMore || second.Rows[0][key].Text != "2" {
				t.Fatal("native top K pagination", e)
			}
			filtered := options(object, `{"data":[[1,0]],"annsField":"vector","filter":"id == 2","limit":3,"searchParams":{}}`)
			restricted, e := runtime.AdvancedLoader(ctx, 167, "vector167", object.Name, filtered)
			if e != nil || len(restricted.Rows) != 1 || restricted.Rows[0][slices.Index(restricted.Columns, "id")].Text != "2" || restricted.HasMore {
				t.Fatal("native search filter", e)
			}
			count, e := runtime.CountObservation(ctx, 167, "vector167", object.Name)
			if e != nil || count.Value != 3 {
				t.Fatal("native count inherited filter", e)
			}
			deploymentEvidence(t, f, "vector167-selector-"+metric, map[string]any{"browse": page, "complete": complete, "search_first": first, "search_second": second, "filtered_search": restricted, "count": count})
		})
	}
	t.Run("strict-read-only-options", func(t *testing.T) {
		runtime, object := reserve("vector167", "metric_cosine")
		for _, raw := range []string{`{"dbName":"other"}`, `{"collectionName":"other"}`, `{"filter":null}`, `{"data":[]}`, `{"data":[[1,0],[0,1]]}`, `{"data":[[1,0]],"limit":0}`, `{"data":[[1,0]],"limit":16385}`, `{"filter":"id == 2","filter":"id == 3"}`, `{"partitionNames":null}`, `{"data":[[1,0]],"searchParams":{"params":{"nprobe":1,"nprobe":2}}}`, `{"limit":1}`, `{"outputFields":["id"]}`, `{"offset":1}`} {
			if runtime.Selector.Validate(raw) == nil {
				t.Fatal("invalid selector accepted", raw)
			}
			if _, e := runtime.AdvancedLoader(ctx, 167, "vector167", object.Name, options(object, raw)); e == nil {
				t.Fatal("invalid native request accepted", raw)
			}
		}
		p, e := runtime.AdvancedLoader(ctx, 167, "vector167", object.Name, options(object, `{"filter":"id == 2"}`))
		if e != nil || len(p.Rows) != 1 {
			t.Fatal("pure validation retired original lease", e)
		}
		for _, raw := range []string{`{"data":[[1]]}`, `{"data":[[1,"0"]]}`, `{"data":[[1,null]]}`, `{"data":[[1,1e50]]}`, `{"data":[[1,0]],"annsField":"id"}`} {
			bounded, original := reserve("vector167", "metric_cosine")
			_, e := bounded.AdvancedLoader(ctx, 167, "vector167", original.Name, options(original, raw))
			var failure *contract.DataReadError
			if !errors.As(e, &failure) {
				t.Fatal("schema validation lost native metadata evidence", e)
			}
			var receipts struct{ Requests []Receipt }
			if json.Unmarshal([]byte(failure.NativeJSON), &receipts) != nil || len(receipts.Requests) != 1 || receipts.Requests[0].Request.Path != "/v2/vectordb/collections/describe" {
				t.Fatal("invalid vector dispatched search")
			}
		}
	})
	for _, key := range []string{"pk", "distance"} {
		t.Run("primary-"+key, func(t *testing.T) {
			runtime, object := reserve("keys167", "key_"+key)
			page, e := runtime.AdvancedLoader(ctx, 167, "keys167", object.Name, options(object, `{"data":[[1,0]],"annsField":"embedding","limit":10}`))
			if e != nil || len(page.Rows) != 1 || len(page.RowRefs) != 0 {
				t.Fatal("native named primary search", e)
			}
			if key == "distance" {
				column := slices.Index(page.Columns, "distance")
				if page.Rows[0][column].Text != "1" || page.ColumnMetadata[column].Key != "" {
					t.Fatal("lost native primary key invented")
				}
			}
			deploymentEvidence(t, f, "vector167-selector-primary-"+key, page)
		})
	}
	t.Run("empty-and-business-error", func(t *testing.T) {
		runtime, object := reserve("vector167", "metric_cosine")
		page, e := runtime.AdvancedLoader(ctx, 167, "vector167", object.Name, options(object, `{"data":[[1,0]],"filter":"id == -999","limit":10}`))
		if e != nil || len(page.Rows) != 0 || page.HasMore || page.NativeReadJSON == "" {
			t.Fatal("empty search", e)
		}
		_, e = runtime.AdvancedLoader(ctx, 167, "vector167", object.Name, options(object, `{"data":[[1,0]],"filter":"native invalid syntax !@","limit":10}`))
		var native *BusinessError
		if !errors.As(e, &native) {
			t.Fatal("native business error", e)
		}
		var failure *contract.DataReadError
		if !errors.As(e, &failure) || failure.Object != object || failure.NativeJSON == "" {
			t.Fatal("original failed read receipt missing")
		}
		var observed struct {
			Object   contract.ObjectRef
			Requests []Receipt
		}
		if json.Unmarshal([]byte(failure.NativeJSON), &observed) != nil || observed.Object != object || len(observed.Requests) < 2 {
			t.Fatal("qualified original failure")
		}
		last := observed.Requests[len(observed.Requests)-1]
		if !last.Submitted || !last.ResponseComplete || last.WriteOutcomeUnknown {
			t.Fatal("native business failure state")
		}
		var request map[string]any
		if decode(last.Request.Body, &request) != nil || request["filter"] != "native invalid syntax !@" {
			t.Fatal("failed original request lost")
		}
		deploymentEvidence(t, f, "vector167-failed-read", json.RawMessage(failure.NativeJSON))

		if _, e = runtime.AdvancedLoader(ctx, 167, "vector167", object.Name, options(object, `{"data":[[1,0]]}`)); !errors.Is(e, ErrRetired) {
			t.Fatal("failed native read replayed", e)
		}
		deploymentEvidence(t, f, "vector167-empty", page)
	})
	t.Run("immutable-native-selection-receipt", func(t *testing.T) {
		runtime, object := reserve("vector167", "metric_cosine")
		o := options(object, `{"data":[[1,0]],"filter":"id == 9007199254740993","limit":1}`)
		p, e := runtime.AdvancedLoader(ctx, 167, "vector167", object.Name, o)
		if e != nil {
			t.Fatal(e)
		}
		var native struct{ Search Receipt }
		if json.Unmarshal([]byte(p.NativeReadJSON), &native) != nil {
			t.Fatal("receipt")
		}
		var body map[string]any
		if decode(native.Search.Request.Body, &body) != nil || body["dbName"] != "vector167" || body["collectionName"] != object.Name || body["annsField"] != "vector" {
			t.Fatal("qualified captured native request")
		}
		original := p.NativeReadJSON
		o.FilterValue = `{"filter":"id == 2"}`
		if _, e = runtime.AdvancedLoader(ctx, 167, "vector167", object.Name, o); e != nil || p.NativeReadJSON != original {
			t.Fatal("later read altered original search", e)
		}
		if !strings.Contains(p.ReadNotice, "distance") {
			t.Fatal("score scope hidden")
		}
	})
}
