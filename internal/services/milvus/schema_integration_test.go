package milvus

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func schemaFixture(t *testing.T) deploymentFixture {
	t.Helper()
	f := deployment(t)
	if os.Getenv("NYADB_MILVUS_SCHEMA_IT") != "1" {
		t.Skip("owned native schema fixture required")
	}
	return f
}

func TestMilvusSchemaNativeGeometry(t *testing.T) {
	f := schemaFixture(t)
	cfg := f.config(f.Targets[0].Mode, f.Targets[0].Endpoint)
	admin := deploymentReady(t, cfg, f.Password)
	session := scopedSession(t, 171, cfg, f.Password)
	db := "geometry171"
	nativeCall(t, admin, "databases/create", map[string]any{"dbName": db})
	for _, nullable := range []bool{false, true} {
		name := "required"
		if nullable {
			name = "nullable"
		}
		t.Run(name, func(t *testing.T) {
			common := map[string]any{"dbName": db, "collectionName": name}
			fields := []any{map[string]any{"fieldName": "id", "dataType": "Int64", "isPrimary": true}, map[string]any{"fieldName": "vector", "dataType": "FloatVector", "elementTypeParams": map[string]any{"dim": "2"}}, map[string]any{"fieldName": "shape", "dataType": "Geometry", "nullable": nullable}, map[string]any{"fieldName": "title", "dataType": "VarChar", "elementTypeParams": map[string]any{"max_length": "128"}}}
			nativeCall(t, admin, "collections/create", map[string]any{"dbName": db, "collectionName": name, "schema": map[string]any{"autoId": false, "enableDynamicField": true, "fields": fields}, "indexParams": []any{map[string]any{"fieldName": "vector", "metricType": "COSINE", "indexType": "AUTOINDEX"}}, "params": map[string]any{"consistencyLevel": "Strong"}})
			values := []string{"POINT (1 2)", "LINESTRING (0 0, 1 1, 2 2)", "POLYGON ((0 0, 0 2, 2 2, 2 0, 0 0))", "MULTIPOINT ((1 2), (3 4))", "POINT EMPTY"}
			receipts := []Receipt{}
			for i, shape := range values {
				body := map[string]any{"dbName": db, "collectionName": name, "data": []any{map[string]any{"id": i + 1, "vector": []int{1, 0}, "shape": shape, "title": "original", "literal": "POINT (NaN NaN)"}}}
				probe := deploymentReady(t, cfg, f.Password)
				r, e := probe.Do(t.Context(), request("entities/insert", body))
				probe.Close()
				receipts = append(receipts, r)
				if f.Version == "2.5.10" {
					var ne *BusinessError
					if !errors.As(e, &ne) || ne.Code != 1804 {
						t.Fatal("native Geometry limitation", e)
					}
				} else if e != nil {
					t.Fatal(e)
				}
			}
			object := session.Namespace(db).Object("table", name)
			doc, e := session.ReserveDataDocument(object)
			if e != nil {
				t.Fatal(e)
			}
			defer doc.Close()
			l := doc.(*dataLease)
			page, e := l.page(t.Context(), 171, db, name, contract.DataOptions{Object: object, Limit: 20})
			if f.Version == "2.5.10" {
				var ne *BusinessError
				var read *contract.DataReadError
				if !errors.As(e, &ne) || ne.Code != 65535 || !errors.As(e, &read) || read.NativeJSON == "" || page != nil {
					t.Fatal("native Geometry read failure lost", e)
				}
				deploymentEvidence(t, f, "schema171-geometry-"+name, map[string]any{"unsupported": true, "insert_receipts": receipts, "read_receipt": read.NativeJSON, "native_code": ne.Code})
				return
			}
			if e != nil || len(page.Rows) != 5 || page.Editable == nil || !*page.Editable {
				t.Fatal("Geometry page", e)
			}
			column := slices.Index(page.Columns, "shape")
			if column < 0 || page.ColumnMetadata[column].ValueKind != contract.Text {
				t.Fatal("Geometry text metadata")
			}
			originals := []*contract.DataRow{}
			for _, ref := range page.RowRefs {
				row, e := l.row(t.Context(), 171, db, name, *ref)
				if e != nil {
					t.Fatal(e)
				}
				originals = append(originals, row)
				plan, e := l.previewEdits(t.Context(), 171, db, name, []contract.DataEdit{{Kind: "update", Original: row.Snapshot, Values: map[string]contract.DataValue{"title": {Kind: contract.Text, Text: "preserved"}}}})
				if e != nil {
					t.Fatal(e)
				}
				result, e := l.submitEdits(t.Context(), 171, db, name, plan)
				if e != nil || !contract.DataWriteComplete(result, 1) {
					t.Fatal("native WKT preservation", e)
				}
			}
			page, e = l.page(t.Context(), 171, db, name, contract.DataOptions{Object: object, Limit: 20})
			if e != nil {
				t.Fatal(e)
			}
			row, e := l.row(t.Context(), 171, db, name, *page.RowRefs[0])
			if e != nil {
				t.Fatal(e)
			}
			for _, invalid := range []contract.DataValue{{Kind: contract.JSON, Text: `"POINT (1 2)"`}, {Kind: contract.Text, Text: ""}, {Kind: contract.Text, Text: "POINT\x00(1 2)"}} {
				if _, e := l.previewEdits(t.Context(), 171, db, name, []contract.DataEdit{{Kind: "update", Original: row.Snapshot, Values: map[string]contract.DataValue{"shape": invalid}}}); e == nil {
					t.Fatal("non-WKT input kind accepted")
				}
			}
			value := contract.DataValue{Kind: contract.Text, Text: "POINT (3 4)"}
			if nullable {
				value = contract.DataValue{Null: true}
			}
			plan, e := l.previewEdits(t.Context(), 171, db, name, []contract.DataEdit{{Kind: "update", Original: row.Snapshot, Values: map[string]contract.DataValue{"shape": value}}})
			if e != nil {
				t.Fatal(e)
			}
			result, e := l.submitEdits(t.Context(), 171, db, name, plan)
			if e != nil || !contract.DataWriteComplete(result, 1) {
				t.Fatal("Geometry edit", e)
			}
			if _, e = l.submitEdits(t.Context(), 171, db, name, plan); e == nil {
				t.Fatal("Geometry replay")
			}
			common["filter"] = ""
			common["outputFields"] = []string{"*"}
			common["limit"] = 20
			common["consistencyLevel"] = "Strong"
			after := nativeCall(t, admin, "entities/query", common)
			deploymentEvidence(t, f, "schema171-geometry-"+name, map[string]any{"unsupported": false, "insert_receipts": receipts, "originals": originals, "edited_id": row.Values["id"], "after": after, "result": result, "no_replay": true})
			// A malformed native WKT acknowledgement must retain its error and
			// block replay. Its later unchanged row cannot turn it into success.
			page, e = l.page(t.Context(), 171, db, name, contract.DataOptions{Object: object, Limit: 20})
			if e != nil {
				t.Fatal(e)
			}
			row, e = l.row(t.Context(), 171, db, name, *page.RowRefs[0])
			if e != nil {
				t.Fatal(e)
			}
			plan, e = l.previewEdits(t.Context(), 171, db, name, []contract.DataEdit{{Kind: "update", Original: row.Snapshot, Values: map[string]contract.DataValue{"shape": {Kind: contract.Text, Text: "POINT (oops)"}}}})
			if e != nil {
				t.Fatal(e)
			}
			failed, e := l.submitEdits(t.Context(), 171, db, name, plan)
			if e == nil || failed == nil || !failed.CommitUncertain || !failed.Incomplete || failed.CommitConfirmed || failed.Applied != 0 {
				t.Fatal("native WKT failure became success", e)
			}
			if _, e = l.submitEdits(t.Context(), 171, db, name, plan); e == nil {
				t.Fatal("native WKT failure replayed")
			}
			deploymentEvidence(t, f, "schema171-geometry-"+name+"-failure", map[string]any{"result": failed, "after": nativeCall(t, admin, "entities/query", common), "no_replay": true})
		})
	}
}

func TestMilvusSchemaNativeDefaults(t *testing.T) {
	f := schemaFixture(t)
	cfg := f.config(f.Targets[0].Mode, f.Targets[0].Endpoint)
	admin := deploymentReady(t, cfg, f.Password)
	session := scopedSession(t, 171, cfg, f.Password)
	db, name := "defaults171", "rows"
	nativeCall(t, admin, "databases/create", map[string]any{"dbName": db})
	fields := []any{map[string]any{"fieldName": "id", "dataType": "Int64", "isPrimary": true}, map[string]any{"fieldName": "vector", "dataType": "FloatVector", "elementTypeParams": map[string]any{"dim": "2"}}, map[string]any{"fieldName": "note", "dataType": "VarChar", "nullable": true, "elementTypeParams": map[string]any{"max_length": "128"}}, map[string]any{"fieldName": "status", "dataType": "VarChar", "defaultValue": "new", "elementTypeParams": map[string]any{"max_length": "128"}}, map[string]any{"fieldName": "counter", "dataType": "Int64", "defaultValue": json.Number("9007199254740993")}, map[string]any{"fieldName": "items", "dataType": "Array", "elementDataType": "Int64", "nullable": true, "elementTypeParams": map[string]any{"max_capacity": "8"}}, map[string]any{"fieldName": "payload", "dataType": "JSON", "nullable": true}}
	nativeCall(t, admin, "collections/create", map[string]any{"dbName": db, "collectionName": name, "schema": map[string]any{"autoId": false, "fields": fields}, "indexParams": []any{map[string]any{"fieldName": "vector", "metricType": "COSINE", "indexType": "AUTOINDEX"}}, "params": map[string]any{"consistencyLevel": "Strong"}})
	rows := []map[string]any{{}, {"note": nil, "items": nil, "payload": nil}, {"note": "", "items": []any{}, "payload": map[string]any{"exact": json.Number("9007199254740993")}}, {"note": "猫😀", "items": []any{json.Number("9007199254740993"), json.Number("-1")}, "payload": map[string]any{"exact": json.Number("9007199254740993")}, "status": "custom", "counter": -1}}
	for i, row := range rows {
		row["id"] = i + 1
		row["vector"] = []int{1, 0}
	}
	nativeCall(t, admin, "entities/insert", map[string]any{"dbName": db, "collectionName": name, "data": rows})
	object := session.Namespace(db).Object("table", name)
	doc, e := session.ReserveDataDocument(object)
	if e != nil {
		t.Fatal(e)
	}
	defer doc.Close()
	l := doc.(*dataLease)
	page, e := l.page(t.Context(), 171, db, name, contract.DataOptions{Object: object, Limit: 10})
	if e != nil || len(page.Rows) != 4 {
		t.Fatal("default rows", e)
	}
	metadata, e := l.metadata(t.Context(), 171, db, name)
	if e != nil {
		t.Fatal(e)
	}
	sessionMetadata, e := session.TableMetadata(t.Context(), object)
	if e != nil || !reflect.DeepEqual(metadata.Columns, sessionMetadata.Columns) || !reflect.DeepEqual(page.ColumnMetadata, metadata.Columns) {
		t.Fatal("default metadata differs", e)
	}
	for _, col := range metadata.Columns {
		if col.Name == "status" || col.Name == "counter" {
			if col.Default == nil {
				t.Fatal("native default missing")
			}
		}
	}
	before := []*contract.DataRow{}
	for _, ref := range page.RowRefs {
		row, e := l.row(t.Context(), 171, db, name, *ref)
		if e != nil {
			t.Fatal(e)
		}
		before = append(before, row)
		id, _ := strconv.Atoi(row.Values["id"].Text)
		if id < 4 && row.Values["counter"].Text != "9007199254740992" {
			t.Fatal("native default rounded value invented", row.Values["counter"])
		}
		if id < 3 && row.Values["items"].Kind != contract.Null || id == 3 && row.Values["items"].Text != "[]" || id == 4 && row.Values["items"].Text != "[9007199254740993,-1]" {
			t.Fatal("Array null/empty/value collapsed")
		}
		values := map[string]contract.DataValue{"note": {Kind: contract.Text, Text: "changed"}}
		if id == 1 {
			for _, field := range []string{"note", "status", "counter", "items", "payload"} {
				values[field] = contract.DataValue{Default: true}
			}
		}
		plan, e := l.previewEdits(t.Context(), 171, db, name, []contract.DataEdit{{Kind: "update", Original: row.Snapshot, Values: values}})
		if e != nil {
			t.Fatal(e)
		}
		result, e := l.submitEdits(t.Context(), 171, db, name, plan)
		if e != nil || !contract.DataWriteComplete(result, 1) {
			t.Fatal("default/preservation write", e)
		}
	}
	after := nativeCall(t, admin, "entities/query", map[string]any{"dbName": db, "collectionName": name, "filter": "", "outputFields": []string{"*"}, "limit": 10, "consistencyLevel": "Strong"})
	deploymentEvidence(t, f, "schema171-defaults", map[string]any{"before": before, "after": after, "metadata": metadata, "session_metadata": sessionMetadata, "native_default_observed": "9007199254740992", "null_empty_distinct": true})
}
