package jsondocument

import (
	"errors"
	"strings"
	"testing"
)

func TestTypedEnvelopeDepthDoesNotRelaxDefault(t *testing.T) {
	raw := []byte(`{"Item":{"deep":` + strings.Repeat(`{"M":{"child":`, 31) + `{"N":"9007199254740993"}` + strings.Repeat(`}}`, 31) + `}}`)
	var value any
	if !errors.Is(Decode(raw, &value, 4096), ErrBounds) {
		t.Fatal("ordinary document depth relaxed")
	}
	if err := DecodeDepth(raw, &value, 4096, 128); err != nil {
		t.Fatal("valid typed envelope", err)
	}
	duplicate := []byte(`{"Item":{"deep":` + strings.Repeat(`{"M":{"child":`, 31) + `{"N":"1","N":"2"}` + strings.Repeat(`}}`, 31) + `}}`)
	if DecodeDepth(duplicate, &value, 4096, 128) == nil {
		t.Fatal("deep duplicate accepted")
	}
	for _, depth := range []int{0, 129} {
		if !errors.Is(DecodeDepth(raw, &value, 4096, depth), ErrBounds) {
			t.Fatal("unbounded parser allowed")
		}
	}
	if DecodeDepth([]byte(strings.Repeat("[", 129)+"0"+strings.Repeat("]", 129)), &value, 4096, 128) == nil {
		t.Fatal("wire depth bound ignored")
	}
}
