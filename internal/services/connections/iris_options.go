package connections

import (
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

type IRISOptions packageConnectionOptions

func irisConfig(p Profile) IRISManagedConfig {
	a := p.IRISOptions
	return IRISManagedConfig{Host: p.Host, Port: int(p.Port), Database: p.Database, Username: p.Username, DriverVersion: a.DriverVersion, DriverSHA256: a.DriverSHA256, ConnectTimeoutSeconds: a.ConnectTimeoutSeconds, QueryTimeoutSeconds: a.QueryTimeoutSeconds}
}

func normalizeIRISProfile(p Profile) (Profile, error) {
	a := p.IRISOptions
	if p.Port == 0 || p.TLSMode != "" || p.MySQLAdvanced != (MySQLAdvanced{}) || a.Version != 1 || a.ConnectTimeoutSeconds < 1 || a.DriverDirectory != "" && (!filepath.IsAbs(a.DriverDirectory) || !validEngineText(a.DriverDirectory, 4096)) {
		return p, ErrInvalid
	}
	c, err := normalizeIRISConfig(irisConfig(p), true)
	p.Database = c.Database
	return p, err
}

func IRISProfileManagedConfig(p Profile) (IRISManagedConfig, error) {
	p, err := NormalizeProfile(p)
	if err != nil || p.Kind != IRIS {
		return IRISManagedConfig{}, ErrInvalid
	}
	return NormalizeIRISManagedConfig(irisConfig(p))
}

func parseIRISURI(u *url.URL) (URIImport, error) {
	// Never import an executable package path or silently ignore JDBC properties.
	if u.RawQuery != "" || u.ForceQuery || strings.HasSuffix(u.Host, ":") || strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") {
		return URIImport{}, ErrURIOptions
	}
	p, _ := Defaults(IRIS)
	p.Host, p.Database = u.Hostname(), strings.TrimPrefix(u.Path, "/")
	p.Name = "InterSystems IRIS · " + p.Host
	if raw := u.Port(); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 16)
		if err != nil || n == 0 {
			return URIImport{}, ErrURI
		}
		p.Port = uint16(n)
	}
	password := ""
	if u.User != nil {
		p.Username = u.User.Username()
		password, _ = u.User.Password()
	}
	p, err := NormalizeProfile(p)
	if err != nil || !utf8.ValidString(password) || strings.ContainsRune(password, 0) {
		return URIImport{}, ErrURI
	}
	return URIImport{Profile: p, Password: password}, nil
}
