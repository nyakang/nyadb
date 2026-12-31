package connections

import (
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
)

type AccessOptions packageConnectionOptions

func accessConfig(p Profile) AccessManagedConfig {
	a := p.AccessOptions
	return AccessManagedConfig{Path: p.Database, Username: p.Username, DriverVersion: a.DriverVersion, DriverSHA256: a.DriverSHA256, ConnectTimeoutSeconds: a.ConnectTimeoutSeconds, QueryTimeoutSeconds: a.QueryTimeoutSeconds}
}

func normalizeAccessProfile(p Profile) (Profile, error) {
	a := p.AccessOptions
	if p.Host != "" || p.Port != 0 || p.TLSMode != "" || p.MySQLAdvanced != (MySQLAdvanced{}) || a.Version != 1 || a.ConnectTimeoutSeconds < 1 || a.DriverDirectory != "" && (!filepath.IsAbs(a.DriverDirectory) || !validEngineText(a.DriverDirectory, 4096)) {
		return p, ErrInvalid
	}
	_, err := normalizeAccessConfig(accessConfig(p), true)
	return p, err
}
func AccessProfileManagedConfig(p Profile) (AccessManagedConfig, error) {
	p, err := NormalizeProfile(p)
	if err != nil || p.Kind != Access {
		return AccessManagedConfig{}, ErrInvalid
	}
	return NormalizeAccessManagedConfig(accessConfig(p))
}

func parseAccessURI(u *url.URL) (URIImport, error) {
	if u.Host != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery {
		return URIImport{}, ErrURIOptions
	}
	path := u.Path
	if runtime.GOOS == "windows" && len(path) >= 4 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	p, _ := Defaults(Access)
	p.Database = filepath.FromSlash(path)
	p.Name = strings.TrimSuffix(filepath.Base(p.Database), filepath.Ext(p.Database))
	p, err := NormalizeProfile(p)
	if err != nil {
		return URIImport{}, ErrURI
	}
	return URIImport{Profile: p}, nil
}
