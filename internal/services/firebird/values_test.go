package firebird

import (
	"encoding/json"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestFirebirdValuesRejectLossyBinaryAndKeepExactScalars(t *testing.T) {
	for _, tc := range []struct {
		typ, raw, text string
		kind           contract.CellKind
	}{
		{"BIGINT", "9223372036854775807", "9223372036854775807", contract.Integer},
		{"DECIMAL", "123456789012345678901234567890.12345678", "123456789012345678901234567890.12345678", contract.Decimal},
		{"BLOB SUB_TYPE TEXT", `"备注 猫"`, "备注 猫", contract.Text},
		{"BLOB SUB_TYPE BINARY", `"0x00ff805c270a"`, "0x00ff805c270a", contract.Binary},
		{"BLOB SUB_TYPE BINARY", `"0x"`, "0x", contract.Binary},
	} {
		c, err := DecodeValue(tc.typ, json.RawMessage(tc.raw))
		if err != nil || c.Kind != tc.kind || c.Display() != tc.text {
			t.Fatal(tc, c, err)
		}
	}
	for _, typ := range []string{"BLOB SUB_TYPE BINARY", "BLOB SUB_TYPE TEXT"} {
		c, err := DecodeValue(typ, json.RawMessage("null"))
		if err != nil || c.Kind != contract.Null {
			t.Fatal(c, err)
		}
	}
	for _, raw := range []string{`"�"`, `"binary"`, `"0x0"`, `"0xgg"`, `{}`, `1`} {
		if _, err := DecodeValue("BLOB SUB_TYPE BINARY", json.RawMessage(raw)); err == nil {
			t.Fatal("lossy binary admitted", raw)
		}
	}
	if _, err := DecodeValue("BLOB SUB_TYPE -7", json.RawMessage(`"value"`)); err == nil {
		t.Fatal("unknown subtype admitted")
	}
}
