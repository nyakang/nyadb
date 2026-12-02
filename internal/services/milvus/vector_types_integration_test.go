package milvus

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestMilvusVectorNativeTypeInputs(t *testing.T) {
	f := deployment(t)
	if os.Getenv("NYADB_MILVUS_TYPES_IT") != "1" {
		t.Skip("owned native vector type fixture required")
	}
	cfg := f.config(f.Targets[0].Mode, f.Targets[0].Endpoint)
	admin := deploymentReady(t, cfg, f.Password)
	nativeCall(t, admin, "databases/create", map[string]any{"dbName": "types169"})
	session := scopedSession(t, 169, cfg, f.Password)
	cases := []struct {
		kind, metric, initial, changed, cell string
		dim                                  int
		invalid                              []string
	}{
		{"Float16Vector", "COSINE", "[1,-2,0.5,0.000000059604644775390625]", "[-0.5,2,-1,0]", "[-0.5,2,-1,0]", 4, []string{"[1,2]", "[65505,0,0,0]", "[1e999,0,0,0]", `"AHwAAAAAAAA="`, `"not base64"`}},
		{"BFloat16Vector", "COSINE", "[1,-2,0.5,9.183549615799121e-41]", "[-0.5,2,-1,0]", "[-0.5,2,-1,0]", 4, []string{"[1,2]", "[3.4e38,0,0,0]", `"gH8AAAAAAAA="`, `"not base64"`}},
		{"BinaryVector", "JACCARD", "[1,128]", "[255,0]", "[255,0]", 16, []string{"[1,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]", "[256,0]", "[-1,0]", "[0.5,0]", `"AQ=="`}},
		{"SparseFloatVector", "IP", `{"0":1,"7":2}`, `{"1":2,"17":3}`, `{"1":2,"17":3}`, 0, []string{`{}`, `{"0":-1}`, `{"0":0}`, `{"01":1}`, `{"4294967295":1}`, `{"1":1e999}`, `{"1":1,"1":2}`, `[1,0]`}},
		{"Int8Vector", "COSINE", "[-128,-1,0,127]", "[127,0,-1,-128]", "[127,0,-1,-128]", 4, []string{"[-129,0,0,0]", "[128,0,0,0]", "[0.5,0,0,0]", "[1,0]", `"gP8Afw=="`}},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			name := strings.ToLower(tc.kind)
			common := map[string]any{"dbName": "types169", "collectionName": name}
			vf := map[string]any{"fieldName": "embedding", "dataType": tc.kind}
			if tc.dim > 0 {
				vf["elementTypeParams"] = map[string]any{"dim": tc.dim}
			}
			index := "AUTOINDEX"
			if tc.dim == 0 {
				index = "SPARSE_INVERTED_INDEX"
			}
			fields := []any{map[string]any{"fieldName": "pk", "dataType": "Int64", "isPrimary": true}, vf, map[string]any{"fieldName": "title", "dataType": "VarChar", "elementTypeParams": map[string]any{"max_length": "128"}}, map[string]any{"fieldName": "payload", "dataType": "JSON"}}
			created, e := admin.native(t.Context(), "collections/create", map[string]any{"dbName": "types169", "collectionName": name, "schema": map[string]any{"autoId": false, "enableDynamicField": false, "fields": fields}, "indexParams": []any{map[string]any{"fieldName": "embedding", "indexName": "embedding_idx", "metricType": tc.metric, "indexType": index}}, "params": map[string]any{"consistencyLevel": "Strong"}})
			if tc.kind == "Int8Vector" && f.Version == "2.5.10" {
				var rejected struct{ Code int }
				if e == nil || json.Unmarshal(created.Body, &rejected) != nil || rejected.Code != 1100 {
					t.Fatal("native unsupported schema evidence", e)
				}
				deploymentEvidence(t, f, "types169-unsupported-int8", created)
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			nativeCall(t, admin, "entities/insert", map[string]any{"dbName": "types169", "collectionName": name, "data": []any{map[string]any{"pk": json.Number("9007199254740993"), "embedding": json.RawMessage(tc.initial), "title": "original", "payload": map[string]any{"exact": json.Number("9007199254740993")}}}})
			document, e := session.ReserveDataDocument(session.Namespace("types169").Object("table", name))
			if e != nil {
				t.Fatal(e)
			}
			defer document.Close()
			l := document.(*dataLease)
			get := func() *contract.RowSnapshot {
				t.Helper()
				p, e := l.page(t.Context(), 169, "types169", name, contract.DataOptions{Object: l.object, Limit: 10})
				if e != nil || len(p.RowSnapshots) != 1 || p.Editable == nil || !*p.Editable {
					t.Fatal("native editable vector page", e)
				}
				i := slices.Index(p.Columns, "embedding")
				if i < 0 || p.Rows[0][i].Value.Kind != contract.JSON || p.ColumnMetadata[i].ValueKind != contract.JSON {
					t.Fatal("vector JSON grid metadata")
				}
				full, e := l.row(t.Context(), 169, "types169", name, *p.RowRefs[0])
				if e != nil || full.Snapshot == nil {
					t.Fatal("native full vector observation", e)
				}
				return full.Snapshot
			}
			apply := func(original *contract.RowSnapshot, values map[string]contract.DataValue) *contract.DataEditResult {
				t.Helper()
				p, e := l.previewEdits(t.Context(), 169, "types169", name, []contract.DataEdit{{Kind: "update", Original: original, Values: values}})
				if e != nil {
					t.Fatal(e)
				}
				r, e := l.submitEdits(t.Context(), 169, "types169", name, p)
				if e != nil || !contract.DataWriteComplete(r, 1) {
					t.Fatal("native vector write", e)
				}
				return r
			}
			query := func() Receipt {
				t.Helper()
				return nativeCall(t, admin, "entities/query", map[string]any{"dbName": "types169", "collectionName": name, "filter": "", "outputFields": []string{"*"}, "limit": 10, "consistencyLevel": "Strong"})
			}
			before := query()
			initial := get()
			preserved := apply(initial, map[string]contract.DataValue{"title": {Kind: contract.Text, Text: "preserved"}})
			unchanged := query()
			beforeRows, unchangedRows := nativeRows(t, before), nativeRows(t, unchanged)
			if !reflect.DeepEqual(beforeRows[0]["embedding"], unchangedRows[0]["embedding"]) || beforeRows[0]["payload"] != unchangedRows[0]["payload"] {
				t.Fatal("whole upsert changed original vector or JSON")
			}
			changed := apply(get(), map[string]contract.DataValue{"embedding": {Kind: contract.JSON, Text: tc.changed}})
			observed := query()
			rows := nativeRows(t, observed)
			if len(rows) != 1 {
				t.Fatal("native row")
			}
			if tc.kind == "Float16Vector" || tc.kind == "BFloat16Vector" || tc.kind == "BinaryVector" {
				encoded, e := json.Marshal(rows[0]["embedding"])
				if e != nil {
					t.Fatal(e)
				}
				apply(get(), map[string]contract.DataValue{"embedding": {Kind: contract.JSON, Text: string(encoded)}})
			}
			final := apply(get(), map[string]contract.DataValue{"title": {Kind: contract.Text, Text: "final"}})
			original := get()
			i := slices.Index(original.Columns, "embedding")
			if i < 0 || original.Original[i].Text != tc.cell {
				t.Fatal("vector numeric display", original.Original)
			}
			for _, bad := range tc.invalid {
				_, e := l.previewEdits(t.Context(), 169, "types169", name, []contract.DataEdit{{Kind: "update", Original: original, Values: map[string]contract.DataValue{"embedding": {Kind: contract.JSON, Text: bad}}}})
				if e == nil {
					t.Fatal("invalid vector accepted", bad)
				}
				raw := `{"data":[` + bad + `],"annsField":"embedding"}`
				selection, e := parseDataSelection(raw)
				if e == nil {
					collection, _, err := admin.Collection(t.Context(), "types169", name)
					if err != nil {
						t.Fatal(err)
					}
					_, _, e = selection.request(collection, contract.DataOptions{Limit: 10})
				}
				if e == nil {
					t.Fatal("invalid search vector accepted", bad)
				}
			}
			searches := []*contract.DataPage{}
			inputs := []string{tc.changed}
			if text, ok := rows[0]["embedding"].(string); ok && tc.kind != "Int8Vector" {
				raw, _ := json.Marshal(text)
				inputs = append(inputs, string(raw))
			}
			for _, input := range inputs {
				p, e := l.page(t.Context(), 169, "types169", name, contract.DataOptions{Object: l.object, Limit: 10, FilterColumn: "_milvus_request", FilterMode: "milvus_native", FilterValue: `{"data":[` + input + `],"annsField":"embedding","limit":10}`})
				if e != nil || len(p.Rows) != 1 || len(p.RowRefs) != 0 || len(p.RowSnapshots) != 0 || p.Editable == nil || *p.Editable {
					t.Fatal("native typed search", e)
				}
				i := slices.Index(p.Columns, "embedding")
				if i < 0 || p.Rows[0][i].Value.Kind != contract.JSON || p.Rows[0][i].Text != tc.cell {
					t.Fatal("typed search projection")
				}
				searches = append(searches, p)
			}
			inserted, e := l.previewEdits(t.Context(), 169, "types169", name, []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"pk": {Kind: contract.Integer, Text: "2"}, "embedding": {Kind: contract.JSON, Text: tc.changed}, "title": {Text: "temporary"}, "payload": {Kind: contract.JSON, Text: `{"temporary":true}`}}}})
			if e != nil {
				t.Fatal(e)
			}
			r, e := l.submitEdits(t.Context(), 169, "types169", name, inserted)
			if e != nil || !contract.DataWriteComplete(r, 1) {
				t.Fatal(e)
			}
			p, e := l.page(t.Context(), 169, "types169", name, contract.DataOptions{Object: l.object, Limit: 10, FilterColumn: "_milvus_request", FilterMode: "milvus_native", FilterValue: `{"filter":"pk == 2"}`})
			if e != nil || len(p.RowSnapshots) != 1 {
				t.Fatal(e)
			}
			deletion, e := l.previewEdits(t.Context(), 169, "types169", name, []contract.DataEdit{{Kind: "delete", Original: p.RowSnapshots[0]}})
			if e != nil {
				t.Fatal(e)
			}
			deleted, e := l.submitEdits(t.Context(), 169, "types169", name, deletion)
			if e != nil || !contract.DataWriteComplete(deleted, 1) {
				t.Fatal(e)
			}
			if _, e = l.submitEdits(t.Context(), 169, "types169", name, deletion); e == nil || errors.Is(e, contract.ErrDataCommitUncertain) {
				t.Fatal("replayed consumed plan", e)
			}
			deploymentEvidence(t, f, "types169-"+name, map[string]any{"before": before, "preserved": preserved, "unchanged": unchanged, "changed": changed, "final": final, "after": query(), "searches": searches, "delete": deleted, "typed_cell": tc.cell, "invalid_inputs_rejected": len(tc.invalid), "no_replay": true, "common": common})
		})
	}
}
