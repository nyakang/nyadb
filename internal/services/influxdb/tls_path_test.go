package influxdb

import "testing"

func TestCertificateHomeAliasesKeepReferencePlatformSemantics(t *testing.T) {
	lookup := func(key string) (string, bool) {
		values := map[string]string{"HOME": "/native/home", "USERPROFILE": `C:\Native\User`}
		v, ok := values[key]
		return v, ok
	}
	for _, c := range []struct{ path, platform, want string }{
		{"~/ca.pem", "linux", "/native/home/ca.pem"}, {"$HOME/ca.pem", "linux", "/native/home/ca.pem"}, {"${HOME}/ca.pem", "linux", "/native/home/ca.pem"},
		{"~", "linux", "/native/home"}, {`~\ca.pem`, "windows", `C:\Native\User\ca.pem`}, {"${HOME}/ca.pem", "windows", `C:\Native\User/ca.pem`},
		{"%USERPROFILE%/ca.pem", "linux", `C:\Native\User/ca.pem`}, {"$HOME_suffix", "linux", "/native/home_suffix"},
		{"~other/ca.pem", "linux", "~other/ca.pem"}, {"${UNKNOWN}/ca.pem", "linux", "${UNKNOWN}/ca.pem"}, {"path/$HOME/ca.pem", "linux", "path/$HOME/ca.pem"},
	} {
		if got := expandCAPathFor(c.path, c.platform, lookup); got != c.want {
			t.Errorf("%s on %s: got %q want %q", c.path, c.platform, got, c.want)
		}
		if got := expandCAPathFor(c.path, c.platform, func(string) (string, bool) { return "", false }); got != c.path {
			t.Errorf("missing environment changed literal %q", c.path)
		}
	}
}
