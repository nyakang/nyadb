package connections

import (
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

func parseFirebirdURI(u *url.URL) (URIImport, error) {
	fail := func() (URIImport, error) { return URIImport{}, ErrURIOptions }
	p, _ := Defaults(Firebird)
	p.Host = u.Hostname()
	if p.Host == "" || strings.HasSuffix(u.Host, ":") || strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") {
		return fail()
	}
	if port := u.Port(); port != "" {
		n, e := strconv.ParseUint(port, 10, 16)
		if e != nil || n == 0 {
			return fail()
		}
		p.Port = uint16(n)
	}
	// Remove the URI path separator exactly once. A leading server slash and
	// Windows drive/UNC spelling are part of the original database identity.
	p.Database = strings.TrimPrefix(u.Path, "/")
	password := ""
	if u.User != nil {
		p.Username = u.User.Username()
		password, _ = u.User.Password()
	}
	options, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return fail()
	}
	seen := map[string]bool{}
	for key, values := range options {
		k := strings.ToLower(key)
		switch k {
		case "rolename":
			k = "role"
		case "sqldialect":
			k = "sql_dialect"
		case "datacharset":
			k = "data_charset"
		case "connecttimeout":
			k = "connect_timeout_seconds"
		}
		if seen[k] || len(values) != 1 {
			return fail()
		}
		seen[k] = true
		v := values[0]
		a := &p.FirebirdOptions
		switch k {
		case "user", "password":
			if u.User != nil {
				return fail()
			}
			if k == "user" {
				p.Username = v
			} else {
				password = v
			}
		case "role":
			a.Role = v
		case "charset":
			a.Charset = v
		case "data_charset":
			a.DataCharset = v
		case "driver_version":
			a.DriverVersion = v
		case "driver_sha256":
			a.DriverSHA256 = v
		case "driver_directory":
			a.DriverDirectory = v
		case "sql_dialect", "connect_timeout_seconds", "query_timeout_seconds", "max_connections", "metadata_reserve", "pool_wait_millis":
			n, e := strconv.Atoi(v)
			if e != nil {
				return fail()
			}
			switch k {
			case "sql_dialect":
				a.SQLDialect = n
			case "connect_timeout_seconds":
				a.ConnectTimeoutSeconds = n
			case "query_timeout_seconds":
				a.QueryTimeoutSeconds = n
			case "max_connections":
				a.MaxConnections = n
			case "metadata_reserve":
				a.MetadataReserve = n
			case "pool_wait_millis":
				a.PoolWaitMillis = n
			}
		default:
			return fail()
		}
	}
	if !utf8.ValidString(password) || len(password) > 65536 || strings.ContainsRune(password, 0) {
		return fail()
	}
	p.Name = "Firebird · " + p.Host
	p, err = NormalizeProfile(p)
	if err != nil {
		return fail()
	}
	return URIImport{Profile: p, Password: password}, nil
}
