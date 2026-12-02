package weaviate

import (
	"errors"
	"strings"
	"testing"
)

func TestRequestRejectsEscapesAndPreservesBody(t *testing.T) {
	for _, source := range []string{"GET https://example.test/v1/meta", "GET //elsewhere/v1/meta", "GET /v1/../admin", "GET /v1/%2e%2e/admin", "GET /v1/schema#fragment", "GET /v1/schema\n{}", "POST /v1/objects\nnot-json", "POST /v1/objects extra\n{}", "PATCH /v1/objects\n{}", "GET /v1/schema?x=%zz"} {
		if _, e := ParseRequest(source); e == nil {
			t.Errorf("accepted %q", source)
		}
	}
	body := "{\"exact\":9007199254740993,\"text\":\"a;b\"}  "
	r, e := ParseRequest("POST /v1/objects\n" + body)
	if e != nil || string(r.Body) != body {
		t.Fatal(r, e)
	}
	if e = validateRequest(Request{Method: "POST", Path: "/v1/objects", Body: []byte(strings.Repeat("x", RequestLimit+1))}); !errors.Is(e, ErrBounds) {
		t.Fatal(e)
	}
}
