package milvus

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestMilvusDataNativeWritePlans(t *testing.T) {
	f := deployment(t)
	if os.Getenv("NYADB_MILVUS_WRITE_IT") != "1" {
		t.Skip("owned native write fixture required")
	}
	target := f.Targets[0]
	cfg := f.config(target.Mode, target.Endpoint)
	admin := deploymentReady(t, cfg, f.Password)
	nativeCall(t, admin, "databases/create", map[string]any{"dbName": "write168"})
	createCollection(t, admin, "write168", "entities")
	nativeCall(t, admin, "entities/insert", map[string]any{"dbName": "write168", "collectionName": "entities", "data": []any{map[string]any{"id": json.Number("9007199254740993"), "vector": []int{1, 0}, "title": "original", "preserved": "keep", "dynamic_big": json.Number("9007199254740993")}}})
	session := scopedSession(t, 168, cfg, f.Password)
	ctx := context.Background()
	reserve := func(name string) *dataLease {
		t.Helper()
		v, e := session.ReserveDataDocument(session.Namespace("write168").Object("table", name))
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { v.Close() })
		return v.(*dataLease)
	}
	row := func(l *dataLease) *contract.RowSnapshot {
		t.Helper()
		p, e := l.page(ctx, 168, "write168", l.object.Name, contract.DataOptions{Object: l.object, Limit: 10})
		if e != nil || len(p.RowRefs) != 1 {
			t.Fatal("original page", e)
		}
		r, e := l.row(ctx, 168, "write168", l.object.Name, *p.RowRefs[0])
		if e != nil {
			t.Fatal(e)
		}
		return r.Snapshot
	}
	update := func(original *contract.RowSnapshot, text string) []contract.DataEdit {
		return []contract.DataEdit{{Kind: "update", Original: original, Values: map[string]contract.DataValue{"title": {Kind: contract.Text, Text: text}}}}
	}
	read := func(filter string) []map[string]any {
		t.Helper()
		return nativeRows(t, nativeCall(t, admin, "entities/query", map[string]any{"dbName": "write168", "collectionName": "entities", "filter": filter, "limit": 10, "outputFields": []string{"*"}, "consistencyLevel": "Strong"}))
	}
	t.Run("immutable-update-original-entity", func(t *testing.T) {
		l := reserve("entities")
		original := row(l)
		edits := update(original, "updated")
		plan, e := l.previewEdits(ctx, 168, "write168", "entities", edits)
		if e != nil {
			t.Fatal(e)
		}
		snapshot := plan.Snapshot()
		raw := snapshot.NativeJSON
		if !strings.Contains(raw, "keep") || !strings.Contains(raw, "9007199254740992") { // Requests/receipt byte arrays are base64, original record remains represented in typed edits.
			var native struct{ Requests []Request }
			if json.Unmarshal([]byte(raw), &native) != nil || len(native.Requests) != 1 || !strings.Contains(string(native.Requests[0].Body), "keep") || !strings.Contains(string(native.Requests[0].Body), "9007199254740992") {
				t.Fatal("whole observed native entity not captured")
			}
		}
		edits[0].Values["title"] = contract.DataValue{Text: "later"}
		snapshot.Edits[0].Values["title"] = contract.DataValue{Text: "mutated snapshot"}
		if plan.Snapshot().Edits[0].Values["title"].Text != "updated" {
			t.Fatal("mutable plan")
		}
		other := reserve("entities")
		if _, e = other.submitEdits(ctx, 168, "write168", "entities", plan); e == nil {
			t.Fatal("foreign handle")
		}
		result, e := l.submitEdits(ctx, 168, "write168", "entities", plan)
		if e != nil || !contract.DataWriteComplete(result, 1) || result.CommitConfirmed || result.Verified || !result.RefreshRequired {
			t.Fatal("native acknowledgement", e)
		}
		saved := result.NativeJSON
		rows := read("id == 9007199254740993")
		if len(rows) != 1 || rows[0]["title"] != "updated" || rows[0]["preserved"] != "keep" || rows[0]["id"] != json.Number("9007199254740993") {
			t.Fatal("whole replacement readback")
		}
		if _, e = l.submitEdits(ctx, 168, "write168", "entities", plan); e == nil {
			t.Fatal("plan replay")
		}
		if _, e = l.previewEdits(ctx, 168, "write168", "entities", update(original, "stale")); !errors.Is(e, contract.ErrDataConflict) {
			t.Fatal("stale original entity accepted", e)
		}
		if result.NativeJSON != saved {
			t.Fatal("later reads changed receipt")
		}
		deploymentEvidence(t, f, "write168-update", map[string]any{"preview": json.RawMessage(raw), "result": result, "native_readback": rows, "immutable": true, "one_attempt": true, "foreign_rejected": true})
	})
	t.Run("insert-and-qualified-delete", func(t *testing.T) {
		l := reserve("entities")
		edits := []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"id": {Kind: contract.Integer, Text: "37"}, "vector": {Kind: contract.JSON, Text: "[0,1]"}, "title": {Kind: contract.Text, Text: "new"}}}}
		plan, e := l.previewEdits(ctx, 168, "write168", "entities", edits)
		if e != nil {
			t.Fatal(e)
		}
		inserted, e := l.submitEdits(ctx, 168, "write168", "entities", plan)
		if e != nil || !contract.DataWriteComplete(inserted, 1) {
			t.Fatal("native upsert new", e)
		}
		rows := read("id == 37")
		if len(rows) != 1 || rows[0]["title"] != "new" {
			t.Fatal("native insertion")
		}
		if _, e = l.previewEdits(ctx, 168, "write168", "entities", edits); !errors.Is(e, contract.ErrDataConflict) {
			t.Fatal("existing entity silently replaced", e)
		}
		p, e := l.page(ctx, 168, "write168", "entities", contract.DataOptions{Object: l.object, Limit: 10, FilterColumn: "_milvus_request", FilterMode: "milvus_native", FilterValue: `{"filter":"id == 37"}`})
		if e != nil || len(p.RowSnapshots) != 1 {
			t.Fatal(e)
		}
		plan, e = l.previewEdits(ctx, 168, "write168", "entities", []contract.DataEdit{{Kind: "delete", Original: p.RowSnapshots[0]}})
		if e != nil {
			t.Fatal(e)
		}
		deleted, e := l.submitEdits(ctx, 168, "write168", "entities", plan)
		if e != nil || !contract.DataWriteComplete(deleted, 1) || len(read("id == 37")) != 0 {
			t.Fatal("native delete", e)
		}
		deploymentEvidence(t, f, "write168-insert-delete", map[string]any{"insert": inserted, "delete": deleted, "insert_readback": rows, "deleted_empty": true})
	})
	t.Run("original-change-blocks-submit", func(t *testing.T) {
		l := reserve("entities")
		original := row(l)
		plan, e := l.previewEdits(ctx, 168, "write168", "entities", update(original, "never"))
		if e != nil {
			t.Fatal(e)
		}
		nativeCall(t, admin, "entities/upsert", map[string]any{"dbName": "write168", "collectionName": "entities", "data": []any{map[string]any{"id": json.Number("9007199254740993"), "vector": []int{1, 0}, "title": "concurrent", "new_field": "extra"}}})
		result, e := l.submitEdits(ctx, 168, "write168", "entities", plan)
		if !errors.Is(e, contract.ErrDataConflict) || !result.Incomplete || result.Applied != 0 || result.CommitUncertain || result.Sequential.Statements[0].State != contract.DataWriteNotSent {
			t.Fatal("original conflict submitted", e)
		}
		rows := read("id == 9007199254740993")
		if rows[0]["title"] != "concurrent" {
			t.Fatal("conflict overwrote entity")
		}
		fresh := row(l)
		if _, e = l.previewEdits(ctx, 168, "write168", "entities", update(fresh, "replay")); !errors.Is(e, contract.ErrDataCommitUncertain) {
			t.Fatal("incomplete plan admitted another write", e)
		}
		deploymentEvidence(t, f, "write168-conflict", map[string]any{"result": result, "native_readback": rows, "later_read_did_not_unblock": true})
	})
	t.Run("forged-observation-and-release", func(t *testing.T) {
		l := reserve("entities")
		original := row(l)
		original.Original[0].Text = "forged"
		if _, e := l.previewEdits(ctx, 168, "write168", "entities", update(original, "no")); !errors.Is(e, contract.ErrDataConflict) {
			t.Fatal("forged value observation", e)
		}
		original = row(l)
		plan, e := l.previewEdits(ctx, 168, "write168", "entities", update(original, "unused"))
		if e != nil {
			t.Fatal(e)
		}
		plan.Close()
		if _, e = l.submitEdits(ctx, 168, "write168", "entities", plan); e == nil {
			t.Fatal("closed preview used")
		}
		plan, e = l.previewEdits(ctx, 168, "write168", "entities", update(original, "unused"))
		if e != nil {
			t.Fatal(e)
		}
		l.Close()
		if plan.Snapshot().NativeJSON != "" {
			t.Fatal("close retained preview")
		}
	})
	t.Run("collection-recreation", func(t *testing.T) {
		createCollection(t, admin, "write168", "recreated")
		nativeCall(t, admin, "entities/insert", map[string]any{"dbName": "write168", "collectionName": "recreated", "data": []any{map[string]any{"id": 1, "vector": []int{1, 0}, "title": "old"}}})
		l := reserve("recreated")
		plan, e := l.previewEdits(ctx, 168, "write168", "recreated", update(row(l), "never"))
		if e != nil {
			t.Fatal(e)
		}
		nativeCall(t, admin, "collections/drop", map[string]any{"dbName": "write168", "collectionName": "recreated"})
		createCollection(t, admin, "write168", "recreated")
		result, e := l.submitEdits(ctx, 168, "write168", "recreated", plan)
		if !errors.Is(e, contract.ErrDataConflict) || result.Applied != 0 {
			t.Fatal("recreated collection accepted", e)
		}
		deploymentEvidence(t, f, "write168-recreation", result)
	})
	for _, kind := range []string{"Int64", "VarChar"} {
		t.Run("typed-"+kind, func(t *testing.T) {
			name := "typed_" + strings.ToLower(kind)
			keyField := map[string]any{"fieldName": "pk", "dataType": kind, "isPrimary": true}
			var key any = json.Number("9007199254740993")
			keyValue := contract.DataValue{Kind: contract.Integer, Text: "17"}
			if kind == "VarChar" {
				key = `quote"猫\next`
				keyField["elementTypeParams"] = map[string]any{"max_length": "256"}
				keyValue = contract.DataValue{Kind: contract.Text, Text: "new"}
			}
			fields := []any{keyField, map[string]any{"fieldName": "vector", "dataType": "FloatVector", "elementTypeParams": map[string]any{"dim": "2"}}, map[string]any{"fieldName": "title", "dataType": "VarChar", "elementTypeParams": map[string]any{"max_length": "128"}}, map[string]any{"fieldName": "optional", "dataType": "VarChar", "nullable": true, "elementTypeParams": map[string]any{"max_length": "128"}}, map[string]any{"fieldName": "defaulted", "dataType": "Int64", "defaultValue": 7}}
			common := map[string]any{"dbName": "write168", "collectionName": name}
			nativeCall(t, admin, "collections/create", map[string]any{"dbName": "write168", "collectionName": name, "schema": map[string]any{"autoId": false, "enableDynamicField": false, "fields": fields}, "indexParams": []any{map[string]any{"fieldName": "vector", "indexName": "vector_idx", "metricType": "COSINE", "indexType": "AUTOINDEX"}}, "params": map[string]any{"consistencyLevel": "Strong"}})
			nativeCall(t, admin, "entities/insert", map[string]any{"dbName": "write168", "collectionName": name, "data": []any{map[string]any{"pk": key, "vector": []int{1, 0}, "title": "before", "optional": "keep", "defaulted": 9}}})
			l := reserve(name)
			original := row(l)
			plan, e := l.previewEdits(ctx, 168, "write168", name, update(original, "after"))
			if e != nil {
				t.Fatal(e)
			}
			result, e := l.submitEdits(ctx, 168, "write168", name, plan)
			if e != nil || !contract.DataWriteComplete(result, 1) {
				t.Fatal(e)
			}
			common["filter"] = ""
			common["limit"] = 10
			common["outputFields"] = []string{"*"}
			common["consistencyLevel"] = "Strong"
			preserved := nativeRows(t, nativeCall(t, admin, "entities/query", common))
			if len(preserved) != 1 || preserved[0]["optional"] != "keep" || preserved[0]["defaulted"] != json.Number("9") || preserved[0]["pk"] != key {
				t.Fatal("typed original fields lost")
			}
			original = row(l)
			edits := []contract.DataEdit{{Kind: "update", Original: original, Values: map[string]contract.DataValue{"optional": {Default: true}, "defaulted": {Default: true}}}}
			plan, e = l.previewEdits(ctx, 168, "write168", name, edits)
			if e != nil {
				t.Fatal(e)
			}
			reset, e := l.submitEdits(ctx, 168, "write168", name, plan)
			if e != nil || !contract.DataWriteComplete(reset, 1) {
				t.Fatal(e)
			}
			resetRows := nativeRows(t, nativeCall(t, admin, "entities/query", common))
			if len(resetRows) != 1 || resetRows[0]["optional"] != nil || resetRows[0]["defaulted"] != json.Number("7") || resetRows[0]["title"] != "after" {
				t.Fatal("explicit native default semantics")
			}
			missing := []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"pk": keyValue, "vector": {Kind: contract.JSON, Text: "[1,0]"}}}}
			if _, e = l.previewEdits(ctx, 168, "write168", name, missing); !errors.Is(e, ErrInvalid) {
				t.Fatal("missing required string would become empty", e)
			}
			original = row(l)
			if _, e = l.previewEdits(ctx, 168, "write168", name, []contract.DataEdit{{Kind: "update", Original: original, Values: map[string]contract.DataValue{"extra": {Kind: contract.JSON, Text: `{"valid":true}`}}}}); !errors.Is(e, contract.ErrUnsupported) {
				t.Fatal("disabled dynamic field accepted", e)
			}
			deploymentEvidence(t, f, "write168-typed-"+strings.ToLower(kind), map[string]any{"updated": result, "reset": reset, "preserved": preserved, "reset_readback": resetRows, "missing_required_rejected": true, "disabled_dynamic_rejected": true})
		})
	}

	t.Run("typed-scalars-and-native-json", func(t *testing.T) {
		fields := []any{map[string]any{"fieldName": "id", "dataType": "Int64", "isPrimary": true}, map[string]any{"fieldName": "vector", "dataType": "FloatVector", "elementTypeParams": map[string]any{"dim": "2"}}, map[string]any{"fieldName": "title", "dataType": "VarChar", "elementTypeParams": map[string]any{"max_length": "64"}}}
		for _, field := range []struct{ name, kind string }{{"flag", "Bool"}, {"n8", "Int8"}, {"n16", "Int16"}, {"n32", "Int32"}, {"n64", "Int64"}, {"f32", "Float"}, {"f64", "Double"}, {"payload", "JSON"}} {
			fields = append(fields, map[string]any{"fieldName": field.name, "dataType": field.kind})
		}
		nativeCall(t, admin, "collections/create", map[string]any{"dbName": "write168", "collectionName": "scalars", "schema": map[string]any{"autoId": false, "enableDynamicField": false, "fields": fields}, "indexParams": []any{map[string]any{"fieldName": "vector", "indexName": "vector_idx", "metricType": "COSINE", "indexType": "AUTOINDEX"}}, "params": map[string]any{"consistencyLevel": "Strong"}})
		nativeCall(t, admin, "entities/insert", map[string]any{"dbName": "write168", "collectionName": "scalars", "data": []any{map[string]any{"id": 1, "vector": []int{1, 0}, "title": "before", "flag": false, "n8": -128, "n16": -32768, "n32": -2147483648, "n64": json.Number("9007199254740993"), "f32": 1.5, "f64": 0.25, "payload": map[string]any{"old": true}}}})
		l := reserve("scalars")
		original := row(l)
		values := map[string]contract.DataValue{"title": {Kind: contract.Text, Text: strings.Repeat("猫", 21)}, "flag": {Kind: contract.Boolean, Text: "true"}, "n8": {Kind: contract.Integer, Text: "127"}, "n16": {Kind: contract.Integer, Text: "32767"}, "n32": {Kind: contract.Integer, Text: "2147483647"}, "n64": {Kind: contract.Integer, Text: "-9007199254740993"}, "f32": {Kind: contract.Decimal, Text: "0.125"}, "f64": {Kind: contract.Decimal, Text: "0.0625"}, "payload": {Kind: contract.JSON, Text: `{"big":9007199254740993,"nested":[1,"猫",true,null]}`}}
		plan, e := l.previewEdits(ctx, 168, "write168", "scalars", []contract.DataEdit{{Kind: "update", Original: original, Values: values}})
		if e != nil {
			t.Fatal(e)
		}
		preview := plan.Snapshot()
		result, e := l.submitEdits(ctx, 168, "write168", "scalars", plan)
		if e != nil || !contract.DataWriteComplete(result, 1) {
			t.Fatal(e)
		}
		receipt := nativeCall(t, admin, "entities/query", map[string]any{"dbName": "write168", "collectionName": "scalars", "filter": "id == 1", "outputFields": []string{"*"}, "limit": 10, "consistencyLevel": "Strong"})
		rows := nativeRows(t, receipt)
		if len(rows) != 1 || rows[0]["n8"] != json.Number("127") || rows[0]["n16"] != json.Number("32767") || rows[0]["n32"] != json.Number("2147483647") || rows[0]["n64"] != json.Number("-9007199254740993") || rows[0]["flag"] != true || rows[0]["f32"] != json.Number("0.125") || rows[0]["f64"] != json.Number("0.0625") || rows[0]["title"] != strings.Repeat("猫", 21) {
			t.Fatal("native scalar readback")
		}
		deploymentEvidence(t, f, "write168-scalars-observed", receipt)
		wire, ok := rows[0]["payload"].(string)
		var payload map[string]any
		if !ok || decode([]byte(wire), &payload) != nil {
			t.Fatal("declared JSON wire shape")
		}

		if payload["big"] != json.Number("9007199254740993") {
			t.Fatal("native declared JSON number", rows[0]["payload"])
		}
		original = row(l)
		for i, name := range original.Columns {
			if name == "payload" && original.Original[i].Kind != contract.JSON {
				t.Fatal("declared JSON became text")
			}
		}
		preservedPlan, e := l.previewEdits(ctx, 168, "write168", "scalars", []contract.DataEdit{{Kind: "update", Original: original, Values: map[string]contract.DataValue{"title": {Kind: contract.Text, Text: "preserve JSON"}}}})
		if e != nil {
			t.Fatal(e)
		}
		preservedResult, e := l.submitEdits(ctx, 168, "write168", "scalars", preservedPlan)
		deploymentEvidence(t, f, "write168-declared-json-attempt", preservedResult)
		if e != nil || !contract.DataWriteComplete(preservedResult, 1) {
			t.Fatal(e)
		}
		preservedReceipt := nativeCall(t, admin, "entities/query", map[string]any{"dbName": "write168", "collectionName": "scalars", "filter": "id == 1", "outputFields": []string{"*"}, "limit": 10, "consistencyLevel": "Strong"})
		preservedRows := nativeRows(t, preservedReceipt)
		if len(preservedRows) != 1 || preservedRows[0]["payload"] != wire || preservedRows[0]["title"] != "preserve JSON" {
			t.Fatal("unmodified declared JSON changed on upsert")
		}
		deploymentEvidence(t, f, "write168-declared-json-preserved", map[string]any{"result": preservedResult, "native_after": preservedReceipt})
		original = row(l)
		for field, value := range map[string]contract.DataValue{"title": {Kind: contract.Text, Text: strings.Repeat("猫", 22)}, "n8": {Kind: contract.Integer, Text: "128"}, "n16": {Kind: contract.Integer, Text: "32768"}, "n32": {Kind: contract.Integer, Text: "2147483648"}, "n64": {Kind: contract.Integer, Text: "9223372036854775808"}, "flag": {Kind: contract.Boolean, Text: "yes"}, "f32": {Kind: contract.Decimal, Text: "1e40"}, "f64": {Kind: contract.Decimal, Text: "1e999"}, "vector": {Kind: contract.JSON, Text: "[1]"}} {
			if _, e = l.previewEdits(ctx, 168, "write168", "scalars", []contract.DataEdit{{Kind: "update", Original: original, Values: map[string]contract.DataValue{field: value}}}); e == nil {
				t.Fatal("invalid scalar admitted", field)
			}
		}
		for _, text := range []string{`{"x":1,"x":2}`, `{"nested":[1e999]}`} {
			if _, e = l.previewEdits(ctx, 168, "write168", "scalars", []contract.DataEdit{{Kind: "update", Original: original, Values: map[string]contract.DataValue{"payload": {Kind: contract.JSON, Text: text}}}}); e == nil {
				t.Fatal("ambiguous/nonfinite declared JSON admitted")
			}
		}
		deploymentEvidence(t, f, "write168-scalars", map[string]any{"preview": preview, "result": result, "native_after": receipt, "native_declared_json_preserved": true, "scalar_bounds_checked": true})
	})

}
