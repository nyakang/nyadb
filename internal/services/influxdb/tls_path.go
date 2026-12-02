package influxdb

import (
	"os"
	"runtime"
	"strings"
)

// Match the reference client's leading home aliases. Leave unknown variables
// and named-user syntax literal; this is not shell expansion.
func expandCAPath(path string) string {
	return expandCAPathFor(path, runtime.GOOS, os.LookupEnv)
}

func expandCAPathFor(path, platform string, lookup func(string) (string, bool)) string {
	homeKey := "HOME"
	if platform == "windows" {
		homeKey = "USERPROFILE"
	}
	for _, prefix := range []string{"~", "$HOME", "${HOME}", "%USERPROFILE%"} {
		if !strings.HasPrefix(path, prefix) {
			continue
		}
		rest := strings.TrimPrefix(path, prefix)
		if prefix == "~" && rest != "" && !strings.HasPrefix(rest, "/") && !strings.HasPrefix(rest, `\`) {
			continue
		}
		key := homeKey
		if prefix == "%USERPROFILE%" {
			key = "USERPROFILE"
		}
		if home, found := lookup(key); found {
			return home + rest
		}
	}
	return path
}
