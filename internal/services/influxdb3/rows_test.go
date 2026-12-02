package influxdb3

import (
	"errors"
	"testing"
)

func TestRowsPreserveNativeNumbersMissingFieldsAndOrder(t *testing.T) {
	rows, e := decodeRows([]byte(`[{"z":9007199254740993,"a":18446744073709551615,"n":null,"t":"2026-12-02T01:02:03.123456789","v":[1,{"x":true}]},{"z":-9223372036854775808}]`))
	if e != nil || len(rows) != 2 || rows[0][0].Name != "z" || rows[0][1].Name != "a" {
		t.Fatal(rows, e)
	}
	for name, want := range map[string]string{"z": "9007199254740993", "a": "18446744073709551615", "n": "null", "t": `"2026-12-02T01:02:03.123456789"`, "v": `[1,{"x":true}]`} {
		got, ok := rows[0].Get(name)
		if !ok || string(got) != want {
			t.Fatal(name, string(got))
		}
		got[0] = '!'
		again, _ := rows[0].Get(name)
		if string(again) != want {
			t.Fatal("cell alias")
		}
	}
	if _, ok := rows[1].Get("n"); ok {
		t.Fatal("missing field was invented")
	}
	for _, bad := range []string{`null`, `{}`, `[null]`, `[{"a":1,"a":2}]`, `[{"":1}]`, `[{"a":NaN}]`, `[] []`, `[{"a":1}`, "[{\"a\":\"\xff\"}]"} {
		if _, e := decodeRows([]byte(bad)); !errors.Is(e, ErrProtocol) {
			t.Fatalf("accepted malformed shape %q: %v", bad, e)
		}
	}
}
