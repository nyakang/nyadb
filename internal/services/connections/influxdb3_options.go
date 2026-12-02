package connections

import (
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// InfluxDB3Options stores versioned transport and authentication policy only.
// Database is the default native database; APIPath is a reverse-proxy prefix.
// Native token credentials remain outside the persisted profile.
type InfluxDB3Options struct {
	Version               int    `json:"version"`
	Auth                  string `json:"auth"`
	CAFile                string `json:"ca_file,omitempty"`
	ServerName            string `json:"server_name,omitempty"`
	APIPath               string `json:"api_path,omitempty"`
	URLParams             string `json:"url_params,omitempty"`
	ConnectTimeoutSeconds int    `json:"connect_timeout_seconds"`
	RequestTimeoutSeconds int    `json:"request_timeout_seconds"`
}

func DefaultInfluxDB3Options() InfluxDB3Options {
	return InfluxDB3Options{Version: 1, Auth: "none", ConnectTimeoutSeconds: 10, RequestTimeoutSeconds: 40}
}
func NormalizeInfluxDB3Options(o InfluxDB3Options) (InfluxDB3Options, error) {
	if o == (InfluxDB3Options{}) {
		o = DefaultInfluxDB3Options()
	}
	if o.Version != 1 || (o.Auth != "none" && o.Auth != "token") || o.ConnectTimeoutSeconds < 1 || o.RequestTimeoutSeconds < 1 {
		return o, ErrInvalid
	}
	c, e := NormalizeInfluxDB3Config(InfluxDB3Config{Endpoint: "https://localhost:8181", Auth: o.Auth, TLSMode: "verify-full", CAFile: o.CAFile, ServerName: o.ServerName, APIPath: o.APIPath, URLParams: o.URLParams, ConnectTimeoutSeconds: o.ConnectTimeoutSeconds, RequestTimeoutSeconds: o.RequestTimeoutSeconds})
	if e != nil {
		return o, e
	}
	o.Auth, o.APIPath, o.URLParams = c.Auth, c.APIPath, c.URLParams
	o.ConnectTimeoutSeconds, o.RequestTimeoutSeconds = c.ConnectTimeoutSeconds, c.RequestTimeoutSeconds
	return o, nil
}
func InfluxDB3ProfileConfig(p Profile) (InfluxDB3Config, error) {
	if p.Kind != InfluxDB3 || p.MySQLAdvanced != (MySQLAdvanced{}) || p.Username != "" || p.Host == "" || p.Port == 0 || strings.ContainsAny(p.Host, "@/?!#\\, \t\r\n") || strings.Contains(p.Host, ":") && net.ParseIP(p.Host) == nil || p.TLSMode != "disable" && p.TLSMode != "verify-full" && p.TLSMode != "require" {
		return InfluxDB3Config{}, ErrInvalid
	}
	o, e := NormalizeInfluxDB3Options(p.InfluxDB3Options)
	if e != nil {
		return InfluxDB3Config{}, e
	}
	scheme := "https"
	if p.TLSMode == "disable" {
		scheme = "http"
	}
	return NormalizeInfluxDB3Config(InfluxDB3Config{Endpoint: scheme + "://" + net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))), Database: p.Database, Auth: o.Auth, TLSMode: p.TLSMode, CAFile: o.CAFile, ServerName: o.ServerName, APIPath: o.APIPath, URLParams: o.URLParams, ConnectTimeoutSeconds: o.ConnectTimeoutSeconds, RequestTimeoutSeconds: o.RequestTimeoutSeconds})
}
func normalizeInfluxDB3Profile(p Profile) (Profile, error) {
	o, e := NormalizeInfluxDB3Options(p.InfluxDB3Options)
	if e != nil {
		return p, e
	}
	p.InfluxDB3Options = o
	_, e = InfluxDB3ProfileConfig(p)
	if e != nil {
		return p, e
	}
	return p, nil
}
func ParseInfluxDB3URI(raw string) (URIImport, error) {
	fail := func() (URIImport, error) { return URIImport{}, ErrURIOptions }
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 16<<10 || !utf8.ValidString(raw) || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return fail()
	}
	u, e := url.Parse(raw)
	if e != nil || !strings.EqualFold(u.Scheme, "influxdb3") || u.Opaque != "" || u.Fragment != "" || strings.ContainsRune(raw, '#') || u.RawPath != "" || u.ForceQuery || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") {
		return fail()
	}
	p, _ := Defaults(InfluxDB3)
	p.Host = u.Hostname()
	p.InfluxDB3Options.APIPath = u.Path
	if port := u.Port(); port != "" {
		n, e := strconv.ParseUint(port, 10, 16)
		if e != nil || n == 0 {
			return fail()
		}
		p.Port = uint16(n)
	}
	secret := ""
	if u.User != nil {
		if value, ok := u.User.Password(); ok {
			if u.User.Username() != "" {
				return fail()
			}
			secret = value
		} else {
			secret = u.User.Username()
		}
		if secret == "" {
			return fail()
		}
		p.InfluxDB3Options.Auth = "token"
	}
	options, e := url.ParseQuery(u.RawQuery)
	if e != nil {
		return fail()
	}
	extra := url.Values{}
	for key, values := range options {
		if len(values) != 1 || values[0] == "" {
			return fail()
		}
		value := values[0]
		switch key {
		case "token":
			if u.User != nil {
				return fail()
			}
			secret = value
		case "database":
			p.Database = value
		case "base_path", "basePath":
			if u.Path != "" && u.Path != "/" || options.Has("base_path") && options.Has("basePath") {
				return fail()
			}
			p.InfluxDB3Options.APIPath = value
		case "auth":
			p.InfluxDB3Options.Auth = value
		case "sslmode":
			p.TLSMode = value
		case "ca_file":
			p.InfluxDB3Options.CAFile = value
		case "server_name":
			p.InfluxDB3Options.ServerName = value
		case "connect_timeout", "request_timeout":
			n, e := strconv.Atoi(value)
			if e != nil || n <= 0 || strconv.Itoa(n) != value {
				return fail()
			}
			if key == "connect_timeout" {
				p.InfluxDB3Options.ConnectTimeoutSeconds = n
			} else {
				p.InfluxDB3Options.RequestTimeoutSeconds = n
			}
		case "client_cert_file", "client_key_file", "ssh", "proxy":
			return fail()
		default:
			extra.Set(key, value)
		}
	}
	p.InfluxDB3Options.URLParams = extra.Encode()
	if secret != "" {
		if auth, ok := options["auth"]; ok && auth[0] != "token" {
			return fail()
		}
		p.InfluxDB3Options.Auth = "token"
	}
	p.Name = "InfluxDB3 · " + p.Host
	if len([]rune(p.Name)) > 120 {
		p.Name = string([]rune(p.Name)[:120])
	}
	p, e = NormalizeProfile(p)
	if e != nil {
		return fail()
	}
	cfg, e := InfluxDB3ProfileConfig(p)
	if e != nil || secret != "" && ValidateInfluxDB3Credential(cfg, secret) != nil {
		return fail()
	}
	return URIImport{Profile: p, Password: secret}, nil
}
