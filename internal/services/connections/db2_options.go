package connections

import (
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

type DB2Options struct {
	packageConnectionOptions
	CertificateFile string `json:"certificate_file,omitempty"`
}

func db2Config(p Profile) DB2ManagedConfig {
	a := p.DB2Options
	return DB2ManagedConfig{TLSMode: p.TLSMode, CertificateFile: a.CertificateFile, Host: p.Host, Port: int(p.Port), Database: p.Database, Username: p.Username, DriverVersion: a.DriverVersion, DriverSHA256: a.DriverSHA256, ConnectTimeoutSeconds: a.ConnectTimeoutSeconds, QueryTimeoutSeconds: a.QueryTimeoutSeconds}
}

func normalizeDB2Profile(p Profile) (Profile, error) {
	a := p.DB2Options
	if p.Port == 0 || p.MySQLAdvanced != (MySQLAdvanced{}) || a.Version != 1 || a.ConnectTimeoutSeconds < 1 || a.DriverDirectory != "" && (!filepath.IsAbs(a.DriverDirectory) || !validEngineText(a.DriverDirectory, 4096)) {
		return p, ErrInvalid
	}
	c, err := normalizeDB2Config(db2Config(p), true)
	p.Database, p.TLSMode = c.Database, c.TLSMode
	return p, err
}

func DB2ProfileManagedConfig(p Profile) (DB2ManagedConfig, error) {
	p, err := NormalizeProfile(p)
	if err != nil || p.Kind != DB2 {
		return DB2ManagedConfig{}, ErrInvalid
	}
	return NormalizeDB2ManagedConfig(db2Config(p))
}

func parseDB2URI(u *url.URL) (URIImport, error) {
	// Never import an executable package path or silently ignore JCC properties.
	if u.RawQuery != "" || u.ForceQuery || strings.HasSuffix(u.Host, ":") || strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") {
		return URIImport{}, ErrURIOptions
	}
	p, _ := Defaults(DB2)
	p.Host, p.Database = u.Hostname(), strings.TrimPrefix(u.Path, "/")
	if database, properties, ok := strings.Cut(p.Database, ":"); ok {
		p.Database = database
		switch strings.TrimSuffix(properties, ";") {
		case "sslConnection=true", "sslConnection=true;sslClientHostnameValidation=BASIC":
			p.TLSMode = "verify-full"
		case "sslConnection=true;sslClientHostnameValidation=OFF":
			p.TLSMode = "verify-ca"
		default:
			return URIImport{}, ErrURIOptions
		}
	}
	p.Name = "IBM Db2 · " + p.Host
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
