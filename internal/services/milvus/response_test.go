package milvus

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestNativeErrorsCannotBecomeSuccessfulEntityRows(t *testing.T) {
	r := Receipt{Status: 200, ResponseComplete: true, Body: []byte(`{"code":1800,"message":"denied","data":[{"id":9007199254740993}]}`)}
	var native *BusinessError
	if _, err := Project(r); !errors.As(err, &native) || native.Code != 1800 {
		t.Fatalf("native error lost: %v", err)
	}
	r.Body = []byte(`{"code":0,"data":[{"id":9007199254740993,"nullable":null,"nested":{"n":9007199254740995},"vector":[0.25,0.75]}]}`)
	p, err := Project(r)
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range p.Columns {
		if name == "id" && p.Rows[0][i] != json.Number("9007199254740993") {
			t.Fatal("integer rounded")
		}
		if name == "nested" && p.Rows[0][i].(map[string]any)["n"] != json.Number("9007199254740995") {
			t.Fatal("nested integer rounded")
		}
	}
	r.ResponseComplete = false
	if _, err := Project(r); err == nil {
		t.Fatal("partial receipt projected")
	}
}

func TestOriginalRequestCloneAndReadClassification(t *testing.T) {
	r, err := ParseRequest("POST v2/vectordb/entities/query\n{\"collectionName\":\"named\",\"filter\":\"id > 0\"}")
	if err != nil || !ReadOnly(r) {
		t.Fatal(err)
	}
	clone := r.Clone()
	r.Body[0] = 'x'
	if clone.Body[0] != '{' {
		t.Fatal("captured request shares input")
	}
	for _, path := range []string{"/v2/vectordb/entities/upsert", "/v2/vectordb/entities/query?operation=upsert", "/different/v2/vectordb/entities/query", "/v2/vectordb/entities/query/"} {
		clone.Path = path
		if ReadOnly(clone) {
			t.Fatalf("unknown route classified as read: %s", path)
		}
	}
	for _, raw := range []string{`{"code":null}`, `{"code":0.5}`, `{"data":[]}`, `null`, `{"code":0} {"code":0}`} {
		if _, err := envelope([]byte(raw)); err == nil {
			t.Fatalf("invalid envelope accepted: %s", raw)
		}
	}
}
