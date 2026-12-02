package milvus

import (
	"encoding/json"
	"errors"
	"github.com/nyakang/nyadb/internal/db/contract"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestMilvusGeneratedNativeSchemas(t *testing.T) {
	f := deployment(t)
	if os.Getenv("NYADB_MILVUS_GENERATED_IT") != "1" {
		t.Skip("owned native generated fixture required")
	}
	cfg := f.config(f.Targets[0].Mode, f.Targets[0].Endpoint)
	admin := deploymentReady(t, cfg, f.Password)
	nativeCall(t, admin, "databases/create", map[string]any{"dbName": "generated170"})
	session := scopedSession(t, 170, cfg, f.Password)
	cases := []struct{ kind, initial, changed string }{
		{"Bool", "[true,false]", "[false,true]"}, {"Int8", "[-128,127]", "[127,-128]"}, {"Int16", "[-32768,32767]", "[32767,-32768]"}, {"Int32", "[-2147483648,2147483647]", "[2147483647,-2147483648]"}, {"Int64", "[9007199254740993,-1]", "[-9007199254740993,9007199254740993]"}, {"Float", "[0.125,-0.5]", "[0.5,-0.125]"}, {"Double", "[0.125,-0.5]", "[0.5,-0.125]"}, {"VarChar", `["quote\"猫","next"]`, `["猫😀","last"]`}, {"BM25", "", ""}, {"AutoIDInt64", "", ""}, {"AutoIDVarChar", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			name := strings.ToLower(tc.kind)
			auto := strings.HasPrefix(tc.kind, "AutoID")
			bm25 := tc.kind == "BM25"
			array := !auto && !bm25
			keyType := "Int64"
			if tc.kind == "AutoIDVarChar" {
				keyType = "VarChar"
			}
			key := map[string]any{"fieldName": "pk", "dataType": keyType, "isPrimary": true}
			if keyType == "VarChar" {
				key["elementTypeParams"] = map[string]any{"max_length": "128"}
			}
			vector := map[string]any{"fieldName": "embedding", "dataType": "FloatVector", "elementTypeParams": map[string]any{"dim": "2"}}
			title := map[string]any{"fieldName": "title", "dataType": "VarChar", "elementTypeParams": map[string]any{"max_length": "128"}}
			index, metric := "AUTOINDEX", "COSINE"
			if bm25 {
				vector = map[string]any{"fieldName": "embedding", "dataType": "SparseFloatVector"}
				title["elementTypeParams"] = map[string]any{"max_length": "128", "enable_analyzer": true}
				index, metric = "SPARSE_INVERTED_INDEX", "BM25"
			}
			fields := []any{key, vector, title, map[string]any{"fieldName": "payload", "dataType": "JSON"}}
			if array {
				fields = append(fields, map[string]any{"fieldName": "items", "dataType": "Array", "elementDataType": tc.kind, "elementTypeParams": map[string]any{"max_capacity": "8", "max_length": "128"}})
			}
			schema := map[string]any{"autoId": auto, "enableDynamicField": true, "fields": fields}
			if bm25 {
				schema["functions"] = []any{map[string]any{"name": "title_bm25", "type": "BM25", "inputFieldNames": []string{"title"}, "outputFieldNames": []string{"embedding"}, "params": map[string]any{}}}
			}
			nativeCall(t, admin, "collections/create", map[string]any{"dbName": "generated170", "collectionName": name, "schema": schema, "indexParams": []any{map[string]any{"fieldName": "embedding", "indexName": "embedding_idx", "indexType": index, "metricType": metric}}, "params": map[string]any{"consistencyLevel": "Strong"}})
			entity := map[string]any{"pk": json.Number("9007199254740993"), "embedding": []float64{1, 0}, "title": "original cat", "payload": map[string]any{"exact": json.Number("9007199254740993")}, "dynamic_object": map[string]any{"Data": map[string]any{"LongData": map[string]any{"data": []int{1, 2}}}}}
			if auto {
				delete(entity, "pk")
			}
			if bm25 {
				delete(entity, "embedding")
			}
			if array {
				entity["items"] = json.RawMessage(tc.initial)
			}
			nativeCall(t, admin, "entities/insert", map[string]any{"dbName": "generated170", "collectionName": name, "data": []any{entity}})
			doc, e := session.ReserveDataDocument(session.Namespace("generated170").Object("table", name))
			if e != nil {
				t.Fatal(e)
			}
			defer doc.Close()
			l := doc.(*dataLease)
			page := func() *contract.DataPage {
				t.Helper()
				p, e := l.page(t.Context(), 170, "generated170", name, contract.DataOptions{Object: l.object, Limit: 10})
				if e != nil || len(p.Rows) != 1 || p.Editable == nil || !*p.Editable {
					t.Fatal("editable page", e)
				}
				return p
			}
			get := func() *contract.DataRow {
				t.Helper()
				p := page()
				r, e := l.row(t.Context(), 170, "generated170", name, *p.RowRefs[0])
				if e != nil {
					t.Fatal(e)
				}
				return r
			}
			query := func() Receipt {
				return nativeCall(t, admin, "entities/query", map[string]any{"dbName": "generated170", "collectionName": name, "filter": "", "outputFields": []string{"*"}, "limit": 10, "consistencyLevel": "Strong"})
			}
			apply := func(edit contract.DataEdit) (*contract.DataEditResult, contract.DataMutationSnapshot) {
				t.Helper()
				p, e := l.previewEdits(t.Context(), 170, "generated170", name, []contract.DataEdit{edit})
				if e != nil {
					t.Fatal("preview", e)
				}
				snapshot := p.Snapshot()
				r, e := l.submitEdits(t.Context(), 170, "generated170", name, p)
				if e != nil || !contract.DataWriteComplete(r, 1) {
					t.Fatal("write", e)
				}
				if _, e = l.submitEdits(t.Context(), 170, "generated170", name, p); e == nil {
					t.Fatal("replayed plan")
				}
				return r, snapshot
			}
			before := query()
			initial := get()
			oldID := initial.Values["pk"]
			if array {
				if initial.Values["items"].Kind != contract.JSON || initial.Values["items"].Text != tc.initial {
					t.Fatal("typed original array", initial.Values["items"])
				}
			}
			if bm25 {
				structure, e := l.metadata(t.Context(), 170, "generated170", name)
				if e != nil {
					t.Fatal(e)
				}
				found := false
				for _, col := range structure.Columns {
					if col.Name == "embedding" {
						found = col.Generated
					}
				}
				if !found || !strings.Contains(structure.Definition, "title_bm25") {
					t.Fatal("generated structure lost")
				}
				if _, ok := initial.Values["embedding"]; ok {
					t.Fatal("fabricated generated NULL")
				}
				if _, e := l.chunk(t.Context(), 170, "generated170", name, "embedding", initial.Snapshot.Ref, 0, 10); !errors.Is(e, contract.ErrUnsupported) {
					t.Fatal("generated field read", e)
				}
			}
			preserved, preview := apply(contract.DataEdit{Kind: "update", Original: initial.Snapshot, Values: map[string]contract.DataValue{"title": {Kind: contract.Text, Text: "preserved cat"}}})
			unchanged := query()
			next := get()
			if auto {
				if next.Values["pk"].Text == oldID.Text || next.Values["pk"].Kind != oldID.Kind || !strings.Contains(preview.Presentation.Hint, "新主键") {
					t.Fatal("generated identity replacement")
				}
				if _, e := l.row(t.Context(), 170, "generated170", name, initial.Snapshot.Ref); !errors.Is(e, contract.ErrDataConflict) {
					t.Fatal("old identity reused", e)
				}
			}
			if array {
				if !reflect.DeepEqual(next.Values["items"], initial.Values["items"]) {
					t.Fatal("untouched array changed")
				}
				invalid := []string{`null`, `{}`, `[null]`, `[1,2,3,4,5,6,7,8,9]`}
				switch tc.kind {
				case "Bool":
					invalid = append(invalid, `[1]`)
				case "VarChar":
					invalid = append(invalid, `[1]`, `["`+strings.Repeat("猫", 44)+`"]`)
				case "Float":
					invalid = append(invalid, `[3.5e38]`)
				case "Double":
					invalid = append(invalid, `[1e999]`)
				default:
					invalid = append(invalid, `[1.5]`, `[9223372036854775808]`)
				}
				for _, bad := range invalid {
					p, e := l.previewEdits(t.Context(), 170, "generated170", name, []contract.DataEdit{{Kind: "update", Original: next.Snapshot, Values: map[string]contract.DataValue{"items": {Kind: contract.JSON, Text: bad}}}})
					if e == nil {
						p.Close()
						t.Fatal("invalid array admitted", bad)
					}
				}
			}
			if array {
				apply(contract.DataEdit{Kind: "update", Original: next.Snapshot, Values: map[string]contract.DataValue{"items": {Kind: contract.JSON, Text: "[]"}}})
				deploymentEvidence(t, f, "generated170-empty-"+name, query())
				next = get()
				if next.Values["items"].Text != "[]" {
					t.Fatal("empty native array")
				}
			}
			if auto || bm25 {
				field := "pk"
				value := contract.DataValue{Kind: contract.Integer, Text: "1"}
				if bm25 {
					field = "embedding"
					value = contract.DataValue{Kind: contract.JSON, Text: `{"1":2}`}
				}
				p, e := l.previewEdits(t.Context(), 170, "generated170", name, []contract.DataEdit{{Kind: "update", Original: next.Snapshot, Values: map[string]contract.DataValue{field: value}}})
				if e == nil {
					p.Close()
					t.Fatal("generated input writable")
				}
			}
			values := map[string]contract.DataValue{"title": {Kind: contract.Text, Text: "final cat"}}
			if array {
				values["items"] = contract.DataValue{Kind: contract.JSON, Text: tc.changed}
			}
			final, finalPreview := apply(contract.DataEdit{Kind: "update", Original: next.Snapshot, Values: values})
			last := get()
			if array && last.Values["items"].Text != tc.changed {
				t.Fatal("array edit readback", last.Values["items"])
			}
			if auto {
				if last.Values["pk"].Text == next.Values["pk"].Text {
					t.Fatal("second generated replacement")
				}
			}
			// Immutable original identity cannot be submitted by a different lease.
			other, e := session.ReserveDataDocument(l.object)
			if e != nil {
				t.Fatal(e)
			}
			plan, e := l.previewEdits(t.Context(), 170, "generated170", name, []contract.DataEdit{{Kind: "update", Original: last.Snapshot, Values: values}})
			if e != nil {
				t.Fatal(e)
			}
			if _, e := other.(*dataLease).submitEdits(t.Context(), 170, "generated170", name, plan); e == nil {
				t.Fatal("foreign plan submitted")
			}
			plan.Close()
			competing := other.(*dataLease)
			competingPage, e := competing.page(t.Context(), 170, "generated170", name, contract.DataOptions{Object: l.object, Limit: 10})
			if e != nil {
				t.Fatal(e)
			}
			competingPlan, e := competing.previewEdits(t.Context(), 170, "generated170", name, []contract.DataEdit{{Kind: "update", Original: competingPage.RowSnapshots[0], Values: map[string]contract.DataValue{"title": {Kind: contract.Text, Text: "concurrent cat"}}}})
			if e != nil {
				t.Fatal(e)
			}
			if result, e := competing.submitEdits(t.Context(), 170, "generated170", name, competingPlan); e != nil || !contract.DataWriteComplete(result, 1) {
				t.Fatal("concurrent native write", e)
			}
			other.Close()
			if p, e := l.previewEdits(t.Context(), 170, "generated170", name, []contract.DataEdit{{Kind: "update", Original: last.Snapshot, Values: values}}); !errors.Is(e, contract.ErrDataConflict) {
				if p != nil {
					p.Close()
				}
				t.Fatal("stale original admitted", e)
			}
			current := get()
			final, finalPreview = apply(contract.DataEdit{Kind: "update", Original: current.Snapshot, Values: values})
			last = get()
			if auto {
				insert := contract.DataEdit{Kind: "insert", Values: map[string]contract.DataValue{"embedding": {Kind: contract.JSON, Text: "[1,0]"}, "title": {Kind: contract.Text, Text: "batch"}, "payload": {Kind: contract.JSON, Text: `{"batch":true}`}}}
				plan, e := l.previewEdits(t.Context(), 170, "generated170", name, []contract.DataEdit{insert, insert})
				if e != nil {
					t.Fatal(e)
				}
				for _, item := range plan.Snapshot().Items {
					if item.EntityID != "" {
						t.Fatal("fabricated generated key")
					}
				}
				result, e := l.submitEdits(t.Context(), 170, "generated170", name, plan)
				if e != nil || !contract.DataWriteComplete(result, 2) {
					t.Fatal("batch generated insert", e)
				}
				all, e := l.page(t.Context(), 170, "generated170", name, contract.DataOptions{Object: l.object, Limit: 10})
				if e != nil || len(all.Rows) != 3 {
					t.Fatal("batch generated rows", e)
				}
				title := slices.Index(all.Columns, "title")
				deletes := []contract.DataEdit{}
				for i, row := range all.Rows {
					if row[title].Text == "batch" {
						deletes = append(deletes, contract.DataEdit{Kind: "delete", Original: all.RowSnapshots[i]})
					}
				}
				if len(deletes) != 2 {
					t.Fatal("distinct batch identities")
				}
				plan, e = l.previewEdits(t.Context(), 170, "generated170", name, deletes)
				if e != nil {
					t.Fatal(e)
				}
				if result, e = l.submitEdits(t.Context(), 170, "generated170", name, plan); e != nil || !contract.DataWriteComplete(result, 2) {
					t.Fatal("batch original delete", e)
				}
			}
			if bm25 {
				selection := `{"data":["cat"],"annsField":"embedding","limit":1}`
				p, e := l.page(t.Context(), 170, "generated170", name, contract.DataOptions{Object: l.object, Limit: 10, FilterColumn: "_milvus_request", FilterMode: "milvus_native", FilterValue: selection})
				if e != nil || len(p.Rows) != 1 || len(p.RowRefs) != 0 || p.Editable == nil || *p.Editable || slices.Contains(p.Columns, "embedding") {
					t.Fatal("BM25 observation", e)
				}
				deploymentEvidence(t, f, "generated170-bm25-search", p)
			}
			var b, a struct{ Data []map[string]any }
			if decode(before.Body, &b) != nil || decode(unchanged.Body, &a) != nil {
				t.Fatal("native rows")
			}
			if !reflect.DeepEqual(b.Data[0]["dynamic_object"], a.Data[0]["dynamic_object"]) {
				t.Fatal("dynamic object mistaken for array")
			}
			deploymentEvidence(t, f, "generated170-"+name, map[string]any{"before": before, "unchanged": unchanged, "after": query(), "initial": initial, "final_row": last, "preserved": preserved, "final": final, "preview": preview, "final_preview": finalPreview, "array_type": tc.kind, "no_replay": true, "foreign_plan_rejected": true, "stale_original_rejected": true, "empty_arrays_checked": array, "generated_inputs_rejected": auto || bm25, "batch_generated_insert_delete": auto})
		})
	}
}
