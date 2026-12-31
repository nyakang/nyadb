package contract

import "testing"

func TestSequenceSettingsPreserveOnlyCanonicalIntegers(t *testing.T) {
	const beyond = "9223372036854775808"
	s, ok := ParseSequenceSettings(beyond, "-7", "-9223372036854775808", "10000000000000000000000", "3", true)
	if !ok || s.WideStart != beyond || s.Min != -9223372036854775808 || s.WideMin != "" || s.WideMax != "10000000000000000000000" || s.Increment != -7 || s.Cache != 3 {
		t.Fatal("lost mixed width sequence settings", s)
	}
	if _, ok := ParseSequenceSettings(beyond, "1", "0", beyond, "3", false); ok {
		t.Fatal("ordinary sequence overflow")
	}
	for _, v := range []string{"", "-0", "+1", "07", " 5", "1;", "1.0", "1e3", "2\n", "12345678901234567890123456789012345678901"} {
		if _, ok := ParseSequenceSettings("1", "1", "0", v, "3", true); ok {
			t.Fatalf("accepted invalid sequence bound %q", v)
		}
	}
}
