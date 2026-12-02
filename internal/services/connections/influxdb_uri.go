package connections

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ParseInfluxDBURI imports a native V1/V2 target without opening a connection.
// A missing version means V1; V2 defaults to Flux and requires an explicit org.
// DBRP databases must be selected explicitly with language=influxql. Credentials
// are returned separately and URL paths remain reverse-proxy prefixes.
func ParseInfluxDBURI(raw string) (URIImport, error) {
	fail := func() (URIImport, error) { return URIImport{}, ErrURIOptions }
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 16<<10 || !utf8.ValidString(raw) || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return fail()
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "influxdb") || u.Opaque != "" || u.Fragment != "" || strings.ContainsRune(raw, '#') ||
		u.RawPath != "" || u.ForceQuery || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") {
		return fail()
	}
	values, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return fail()
	}
	for _, entries := range values {
		if len(entries) != 1 || entries[0] == "" {
			return fail()
		}
	}
	p, _ := Defaults(InfluxDB)
	o := &p.InfluxDBOptions
	p.Host, o.APIPath = u.Hostname(), u.Path
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return fail()
		}
		p.Port = uint16(n)
	}
	if version := values.Get("version"); version != "" {
		if version != "1" && version != "2" {
			return fail()
		}
		o.ServerVersion, _ = strconv.Atoi(version)
	}
	if o.ServerVersion == 2 {
		o.Auth, o.Language = "token", "flux"
	}
	if language := values.Get("language"); language != "" {
		o.Language = language
	}
	secret := ""
	if u.User != nil {
		password, hasPassword := u.User.Password()
		if o.ServerVersion == 1 {
			if u.User.Username() == "" {
				return fail()
			}
			p.Username, secret, o.Auth = u.User.Username(), password, "basic"
		} else {
			if hasPassword {
				if u.User.Username() != "" {
					return fail()
				}
				secret = password
			} else {
				secret = u.User.Username()
			}
			if secret == "" {
				return fail()
			}
		}
	}
	if values.Has("token") {
		if u.User != nil || o.ServerVersion != 2 {
			return fail()
		}
		secret = values.Get("token")
	}
	if values.Has("auth") {
		auth := values.Get("auth")
		if (u.User != nil || values.Has("token")) && auth != o.Auth {
			return fail()
		}
		o.Auth = auth
	}
	if values.Has("database") && (values.Has("db") || values.Has("bucket")) || values.Has("db") && values.Has("bucket") ||
		values.Has("bucket") && (o.ServerVersion != 2 || o.Language != "flux") || values.Has("db") && o.Language != "influxql" {
		return fail()
	}
	extra := url.Values{}
	for key, entries := range values {
		value := entries[0]
		switch key {
		case "version", "language", "auth", "token":
			// Already resolved, independently of map iteration order.
		case "database", "db", "bucket":
			p.Database = value
		case "org":
			o.Organization = value
		case "base_path", "basePath":
			if u.Path != "" && u.Path != "/" || values.Has("base_path") && values.Has("basePath") {
				return fail()
			}
			o.APIPath = value
		case "sslmode":
			p.TLSMode = value
		case "ca_file":
			o.CAFile = value
		case "server_name":
			o.ServerName = value
		case "connect_timeout", "request_timeout":
			n, err := strconv.Atoi(value)
			if err != nil || n <= 0 || strconv.Itoa(n) != value {
				return fail()
			}
			if key == "connect_timeout" {
				o.ConnectTimeoutSeconds = n
			} else {
				o.RequestTimeoutSeconds = n
			}
		case "client_cert_file", "client_key_file", "ssh", "proxy":
			return fail()
		default:
			// Case aliases of native selectors are not arbitrary HTTP params.
			switch strings.ToLower(key) {
			case "version", "language", "auth", "basepath", "base_path", "sslmode", "ca_file", "server_name", "connect_timeout", "request_timeout":
				return fail()
			}
			extra.Set(key, value)
		}
	}
	o.URLParams = extra.Encode()
	p.Name = "InfluxDB · " + p.Host
	if len([]rune(p.Name)) > 120 {
		p.Name = string([]rune(p.Name)[:120])
	}
	p, err = NormalizeProfile(p)
	if err != nil {
		return fail()
	}
	cfg, err := InfluxDBProfileConfig(p)
	if err != nil || (u.User != nil || values.Has("token")) && ValidateInfluxDBCredential(cfg, secret) != nil {
		return fail()
	}
	return URIImport{Profile: p, Password: secret}, nil
}
