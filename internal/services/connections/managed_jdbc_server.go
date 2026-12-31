package connections

import (
	"encoding/hex"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

type managedJDBCServer struct {
	Host, Database, Username                   string
	Port                                       int
	DriverVersion, DriverSHA256                string
	ConnectTimeoutSeconds, QueryTimeoutSeconds int
}

var jdbcPackageVersion = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

func normalizeJDBCServer(c managedJDBCServer, port int, databaseName *regexp.Regexp, draft bool) (managedJDBCServer, error) {
	if c.Port == 0 {
		c.Port = port
	}
	if c.ConnectTimeoutSeconds == 0 {
		c.ConnectTimeoutSeconds = 30
	}
	if c.Port < 1 || c.Port > 65535 || c.ConnectTimeoutSeconds < 1 || c.ConnectTimeoutSeconds > 300 || c.QueryTimeoutSeconds < 0 || c.QueryTimeoutSeconds > 3600 {
		return c, ErrInvalid
	}
	// The agent constructs the JDBC URL from host, port and database. No user-supplied
	// properties, alternate URL or credentials may enter that address.
	if c.Host == "" || !validEngineText(c.Host, 253) || strings.ContainsAny(c.Host, " ;=/\\@?#%[]") || strings.Contains(c.Host, ":") && net.ParseIP(c.Host) == nil || !databaseName.MatchString(c.Database) || strings.TrimSpace(c.Username) == "" || !validEngineText(c.Username, 128) {
		return c, ErrInvalid
	}
	c.Database = strings.ToUpper(c.Database)
	if draft && c.DriverVersion == "" && c.DriverSHA256 == "" {
		return c, nil
	}
	if !jdbcPackageVersion.MatchString(c.DriverVersion) || len(c.DriverSHA256) != 64 || strings.ToLower(c.DriverSHA256) != c.DriverSHA256 {
		return c, ErrInvalid
	}
	if _, err := hex.DecodeString(c.DriverSHA256); err != nil {
		return c, ErrInvalid
	}
	return c, nil
}

func parseJDBCServerURI(u *url.URL, kind Kind) (URIImport, error) {
	// Never import an executable package path or silently ignore JDBC properties.
	if u.ForceQuery || strings.HasSuffix(u.Host, ":") || strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") {
		return URIImport{}, ErrURIOptions
	}
	p, _ := Defaults(kind)
	if u.RawQuery != "" {
		values, err := url.ParseQuery(u.RawQuery)
		if kind != Vastbase || err != nil || strings.Contains(u.RawQuery, "&") || len(values["sslmode"]) != 1 {
			return URIImport{}, ErrURIOptions
		}
		switch mode := values.Get("sslmode"); mode {
		case "disable", "require", "verify-ca", "verify-full":
			p.TLSMode = mode
		default:
			return URIImport{}, ErrURIOptions
		}
	}
	d, _ := Describe(kind)
	p.Host, p.Database = u.Hostname(), strings.TrimPrefix(u.Path, "/")
	p.Name = d.Label + " · " + p.Host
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
	if kind.IsSchemaAgent() && !ValidSchemaAgentPassword(kind, password) {
		return URIImport{}, ErrURI
	}
	return URIImport{Profile: p, Password: password}, nil
}
