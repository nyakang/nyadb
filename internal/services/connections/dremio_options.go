package connections

import (
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	DremioLegacy = "legacy"
	DremioFlight = "arrow-flight-sql"
)

type DremioOptions struct {
	packageConnectionOptions
	Mode string `json:"mode"`
}

func (a DremioOptions) DriverClass() string {
	switch a.Mode {
	case DremioLegacy:
		return "com.dremio.jdbc.Driver"
	case DremioFlight:
		return "org.apache.arrow.driver.jdbc.ArrowFlightJdbcDriver"
	}
	return ""
}

var dremioCatalog = regexp.MustCompile("^DREMIO$")

func normalizeDremioProfile(p Profile) (Profile, error) {
	a := p.DremioOptions
	if strings.Contains(p.Host, ",") || p.Port == 0 || p.TLSMode != "" || p.MySQLAdvanced != (MySQLAdvanced{}) || a.DriverClass() == "" || a.Version != 1 || a.ConnectTimeoutSeconds < 1 || a.DriverDirectory != "" && (!filepath.IsAbs(a.DriverDirectory) || !validEngineText(a.DriverDirectory, 4096)) {
		return p, ErrInvalid
	}
	_, err := normalizeJDBCServer(managedJDBCServer{Host: p.Host, Port: int(p.Port), Database: p.Database, Username: p.Username, DriverVersion: a.DriverVersion, DriverSHA256: a.DriverSHA256, ConnectTimeoutSeconds: a.ConnectTimeoutSeconds, QueryTimeoutSeconds: a.QueryTimeoutSeconds}, 31010, dremioCatalog, true)
	return p, err
}

func parseDremioURI(u *url.URL) (URIImport, error) {
	if u.Path != "" && u.Path != "/" || strings.HasSuffix(u.Host, ":") || strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") || u.ForceQuery {
		return URIImport{}, ErrURIOptions
	}
	p, _ := Defaults(Dremio)
	if strings.EqualFold(u.Scheme, "arrow-flight-sql") {
		// The Flight client defaults to encryption. Never silently downgrade it.
		if u.RawQuery != "useEncryption=false" {
			return URIImport{}, ErrURIOptions
		}
		p.DremioOptions.Mode, p.Port = DremioFlight, 32010
	} else if u.RawQuery != "" {
		return URIImport{}, ErrURIOptions
	}
	p.Host = u.Hostname()
	p.Name = "Dremio · " + p.Host
	if raw := u.Port(); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 16)
		if err != nil || n == 0 {
			return URIImport{}, ErrURI
		}
		p.Port = uint16(n)
	}
	p.Username = u.User.Username()
	password, _ := u.User.Password()
	if !utf8.ValidString(password) || strings.ContainsRune(password, 0) {
		return URIImport{}, ErrURI
	}
	// The original JDBC URLs omit credentials. Validate the target before
	// presenting an incomplete username in the editor.
	username := p.Username
	if username == "" {
		p.Username = "draft"
	}
	p, err := NormalizeProfile(p)
	if err != nil {
		return URIImport{}, ErrURI
	}
	p.Username = username
	return URIImport{Profile: p, Password: password}, nil
}
