package connections_test

import (
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestAccessLocalURIAndDraft(t *testing.T) {
	file := filepath.Join(t.TempDir(), "客户 list.accdb")
	path := filepath.ToSlash(file)
	if runtime.GOOS == "windows" {
		path = "/" + path
	}
	encoded := (&url.URL{Path: path}).EscapedPath()
	for _, scheme := range []string{"access://", "jdbc:ucanaccess://"} {
		imp, e := connections.ParseURI(scheme + encoded)
		if e != nil || imp.Profile.Kind != connections.Access || imp.Profile.Database != file || imp.Profile.Name != "客户 list" || imp.Password != "" {
			t.Fatal("local path", e)
		}
		if _, e := connections.AccessProfileManagedConfig(imp.Profile); e == nil {
			t.Fatal("unbound driver accepted")
		}
		imp.Profile.AccessOptions.DriverVersion = "5.3.0"
		imp.Profile.AccessOptions.DriverSHA256 = strings.Repeat("a", 64)
		if cfg, e := connections.AccessProfileManagedConfig(imp.Profile); e != nil || cfg.Path != file {
			t.Fatal("pin", e)
		}
	}
	for _, raw := range []string{"access://other/share.mdb", "access://name:secret@" + encoded, "access://" + encoded + "?memory=false", "jdbc:ucanaccess://" + encoded + ";password=secret", "access://" + encoded + "%3Bfoo.accdb"} {
		if _, e := connections.ParseURI(raw); e == nil || strings.Contains(e.Error(), "secret") {
			t.Fatal("foreign or unsafe URI accepted")
		}
	}
	p, _ := connections.Defaults(connections.SQLite)
	p.Name, p.Database = "mixed", file
	p.AccessOptions.Version = 1
	if _, e := connections.NormalizeProfile(p); e == nil {
		t.Fatal("Access options accepted by SQLite")
	}
}
