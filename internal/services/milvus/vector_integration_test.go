package milvus

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Native evidence precedes the search/editor projection: search score fields
// are not automatically original entity fields, even when names coincide.
func TestMilvusVectorNativeMetricsAndOriginalEntities(t *testing.T) {
	f := deployment(t)
	if os.Getenv("NYADB_MILVUS_VECTOR_IT") != "1" {
		t.Skip("owned native vector fixture required")
	}
	target := f.Targets[0]
	admin := deploymentReady(t, f.config(target.Mode, target.Endpoint), f.Password)
	nativeCall(t, admin, "databases/create", map[string]any{"dbName": "vector167"})
	for _, metric := range []string{"COSINE", "IP", "L2"} {
		t.Run(metric, func(t *testing.T) {
			name := "metric_" + strings.ToLower(metric)
			nativeCall(t, admin, "collections/create", map[string]any{"dbName": "vector167", "collectionName": name, "dimension": 2, "metricType": metric, "idType": "Int64", "autoID": false, "params": map[string]any{"consistencyLevel": "Strong"}})
			data := []any{
				map[string]any{"id": json.Number("9007199254740993"), "vector": []int{1, 0}, "title": "closest; 猫\nnext", "distance": 12345, "dynamic_big": json.Number("9007199254740993"), "dynamic_null": nil},
				map[string]any{"id": 2, "vector": []int{0, 1}, "title": "other", "distance": 23456},
				map[string]any{"id": 3, "vector": []int{-1, 0}, "title": "opposite", "distance": 34567},
			}
			inserted := nativeCall(t, admin, "entities/insert", map[string]any{"dbName": "vector167", "collectionName": name, "data": data})
			read := nativeCall(t, admin, "entities/query", map[string]any{"dbName": "vector167", "collectionName": name, "filter": "id == 9007199254740993", "limit": 10, "outputFields": []string{"*"}, "consistencyLevel": "Strong"})
			original := nativeRows(t, read)
			if len(original) != 1 || original[0]["id"] != json.Number("9007199254740993") || original[0]["distance"] != json.Number("12345") {
				t.Fatal("native original entity changed")
			}
			search := nativeCall(t, admin, "entities/search", map[string]any{"dbName": "vector167", "collectionName": name, "data": []any{[]int{1, 0}}, "annsField": "vector", "limit": 3, "outputFields": []string{"*"}, "consistencyLevel": "Strong"})
			matches := nativeRows(t, search)
			if len(matches) != 3 || matches[0]["id"] != json.Number("9007199254740993") {
				t.Fatal("native nearest primary key", metric)
			}
			filtered := nativeCall(t, admin, "entities/search", map[string]any{"dbName": "vector167", "collectionName": name, "data": []any{[]int{1, 0}}, "annsField": "vector", "filter": "id == 2", "limit": 3, "outputFields": []string{"*"}, "consistencyLevel": "Strong"})
			filteredRows := nativeRows(t, filtered)
			if len(filteredRows) != 1 || filteredRows[0]["id"] != json.Number("2") {
				t.Fatal("native search predicate", metric)
			}
			deploymentEvidence(t, f, "vector167-"+strings.ToLower(metric), map[string]any{"insert": inserted, "original": read, "search": search, "filtered": filtered, "original_fields": original[0], "search_fields": matches[0], "search_distance_matches_entity": matches[0]["distance"] == original[0]["distance"], "exact_primary_key": true})
		})
	}
}

func TestMilvusVectorNativePrimaryKeyNames(t *testing.T) {
	f := deployment(t)
	if os.Getenv("NYADB_MILVUS_VECTOR_IT") != "1" {
		t.Skip("owned native vector fixture required")
	}
	target := f.Targets[0]
	admin := deploymentReady(t, f.config(target.Mode, target.Endpoint), f.Password)
	nativeCall(t, admin, "databases/create", map[string]any{"dbName": "keys167"})
	for _, key := range []string{"pk", "distance"} {
		t.Run(key, func(t *testing.T) {
			name := "key_" + key
			nativeCall(t, admin, "collections/create", map[string]any{"dbName": "keys167", "collectionName": name, "dimension": 2, "metricType": "COSINE", "idType": "Int64", "autoID": false, "primaryFieldName": key, "vectorFieldName": "embedding", "params": map[string]any{"consistencyLevel": "Strong"}})
			schema, _, e := admin.Collection(t.Context(), "keys167", name)
			if e != nil {
				t.Fatal(e)
			}
			found := false
			for _, field := range schema.Fields {
				if field.PrimaryKey && field.Name == key {
					found = true
				}
			}
			if !found {
				t.Fatal("native primary name not applied")
			}
			nativeCall(t, admin, "entities/insert", map[string]any{"dbName": "keys167", "collectionName": name, "data": []any{map[string]any{key: json.Number("9007199254740993"), "embedding": []int{1, 0}, "title": "original custom primary"}}})
			search := nativeCall(t, admin, "entities/search", map[string]any{"dbName": "keys167", "collectionName": name, "data": []any{[]int{1, 0}}, "annsField": "embedding", "limit": 10, "outputFields": []string{}, "consistencyLevel": "Strong"})
			query := nativeCall(t, admin, "entities/query", map[string]any{"dbName": "keys167", "collectionName": name, "filter": "", "limit": 10, "outputFields": []string{"*"}, "consistencyLevel": "Strong"})
			deploymentEvidence(t, f, "vector167-primary-"+key, map[string]any{"schema": schema, "search": search, "query": query, "search_fields": nativeRows(t, search), "original_fields": nativeRows(t, query)})
		})
	}
}
