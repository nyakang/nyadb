package manticorefixture

import (
	"encoding/json"
	"image/png"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
)

type Fixture struct {
	Endpoint, Version, Directory string
	username, password           string
}

func Read(t *testing.T) Fixture {
	t.Helper()
	if os.Getenv("NYADB_MANTICORE_PUBLIC_IT") != "1" {
		t.Skip("requires an owned real Manticore public fixture")
	}
	f := Fixture{Endpoint: os.Getenv("NYADB_MANTICORE_ENDPOINT"), Version: os.Getenv("NYADB_MANTICORE_VERSION"), Directory: os.Getenv("NYADB_MANTICORE_EVIDENCE"), username: os.Getenv("NYADB_MANTICORE_USERNAME"), password: os.Getenv("NYADB_MANTICORE_PASSWORD")}
	if _, _, err := net.SplitHostPort(f.Endpoint); err != nil || f.Directory == "" || f.Version == "" {
		t.Fatal("incomplete native fixture")
	}
	return f
}

func (f Fixture) Profile(t *testing.T, id int64) connections.Profile {
	t.Helper()
	host, port, err := net.SplitHostPort(f.Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		t.Fatal("invalid original port")
	}
	p, err := connections.Defaults(connections.ManticoreSearch)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port, p.Username = id, "Manticore public fixture", host, uint16(n), f.username
	return p
}

func (f Fixture) Secret() string { return f.password }
func (f Fixture) URI() string {
	u := url.URL{Scheme: "manticoresearch", Host: f.Endpoint, Path: "/Manticore"}
	if f.username != "" || f.password != "" {
		u.User = url.UserPassword(f.username, f.password)
	}
	return u.String()
}

func (f Fixture) Evidence(t *testing.T, name string, value any) {
	t.Helper()
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.Directory, name), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

// Screenshot records headless rendering only; native window acceptance is separate.
func (f Fixture) Screenshot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	file, err := os.Create(filepath.Join(f.Directory, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	err = png.Encode(file, tt.Image())
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		t.Fatal("public screenshot unavailable", err, closeErr)
	}
}
