package h2

import "testing"

func TestNativeDriverProfileTranslatesLegacyAlias(t *testing.T) {
	if got := nativeDriverProfile("h2-legacy"); got != "h2-v2" {
		t.Fatalf("legacy profile sent to native agent as %q", got)
	}
	for _, profile := range []string{"h2-auto", "h2-custom", "h2-v1", "h2-v2", "h2-v3"} {
		if got := nativeDriverProfile(profile); got != profile {
			t.Fatalf("profile %q changed to %q", profile, got)
		}
	}
}
