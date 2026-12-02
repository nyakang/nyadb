package connections

import (
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ChromaOptions stores versioned transport and authentication policy only.
// Profile.Username is the native tenant; Profile.Database is its database.
// Native token credentials remain outside the persisted profile.
type ChromaOptions struct {
	Version               int    `json:"version"`
	Auth                  string `json:"auth"`
	CAFile                string `json:"ca_file,omitempty"`
	ServerName            string `json:"server_name,omitempty"`
	ClientCertFile        string `json:"client_cert_file,omitempty"`
	ClientKeyFile         string `json:"client_key_file,omitempty"`
	ConnectTimeoutSeconds int    `json:"connect_timeout_seconds"`
	RequestTimeoutSeconds int    `json:"request_timeout_seconds"`
}

func DefaultChromaOptions() ChromaOptions {
	return ChromaOptions{Version: 1, Auth: "none", ConnectTimeoutSeconds: 10, RequestTimeoutSeconds: 40}
}
func NormalizeChromaOptions(o ChromaOptions) (ChromaOptions, error) {
	if o == (ChromaOptions{}) {
		o = DefaultChromaOptions()
	}
	if o.Version != 1 || (o.Auth != "none" && o.Auth != "token") || o.ConnectTimeoutSeconds < 1 || o.RequestTimeoutSeconds < 1 {
		return o, ErrInvalid
	}
	c, e := NormalizeChromaConfig(ChromaConfig{Endpoint: "https://localhost:8000", Auth: o.Auth, TLSMode: "verify-full", CAFile: o.CAFile, ServerName: o.ServerName, ClientCertFile: o.ClientCertFile, ClientKeyFile: o.ClientKeyFile, ConnectTimeoutSeconds: o.ConnectTimeoutSeconds, RequestTimeoutSeconds: o.RequestTimeoutSeconds})
	if e != nil {
		return o, e
	}
	o.Auth = c.Auth
	o.ConnectTimeoutSeconds, o.RequestTimeoutSeconds = c.ConnectTimeoutSeconds, c.RequestTimeoutSeconds
	return o, nil
}
func ChromaProfileConfig(p Profile) (ChromaConfig, error) {
	if p.Kind != ChromaDB || p.MySQLAdvanced != (MySQLAdvanced{}) || p.Host == "" || p.Port == 0 || strings.ContainsAny(p.Host, "@/?!#\\, \t\r\n") || strings.Contains(p.Host, ":") && net.ParseIP(p.Host) == nil || p.TLSMode != "disable" && p.TLSMode != "verify-full" && p.TLSMode != "require" {
		return ChromaConfig{}, ErrInvalid
	}
	o, e := NormalizeChromaOptions(p.ChromaOptions)
	if e != nil {
		return ChromaConfig{}, e
	}
	scheme := "https"
	if p.TLSMode == "disable" {
		scheme = "http"
	}
	return NormalizeChromaConfig(ChromaConfig{Endpoint: scheme + "://" + net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))), Tenant: p.Username, Database: p.Database, Auth: o.Auth, TLSMode: p.TLSMode, CAFile: o.CAFile, ServerName: o.ServerName, ClientCertFile: o.ClientCertFile, ClientKeyFile: o.ClientKeyFile, ConnectTimeoutSeconds: o.ConnectTimeoutSeconds, RequestTimeoutSeconds: o.RequestTimeoutSeconds})
}
func normalizeChromaProfile(p Profile) (Profile, error) {
	o, e := NormalizeChromaOptions(p.ChromaOptions)
	if e != nil {
		return p, e
	}
	p.ChromaOptions = o
	c, e := ChromaProfileConfig(p)
	if e != nil {
		return p, e
	}
	p.Username, p.Database = c.Tenant, c.Database
	return p, nil
}
func ParseChromaURI(raw string) (URIImport, error) {
	fail := func() (URIImport, error) { return URIImport{}, ErrURIOptions }
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 16<<10 || !utf8.ValidString(raw) || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return fail()
	}
	u, e := url.Parse(raw)
	if e != nil || !strings.EqualFold(u.Scheme, "chromadb") || u.Opaque != "" || u.Fragment != "" || strings.ContainsRune(raw, '#') || u.RawPath != "" || u.ForceQuery || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") {
		return fail()
	}
	p, _ := Defaults(ChromaDB)
	p.Host = u.Hostname()
	if u.Path != "" && u.Path != "/" {
		if !strings.HasPrefix(u.Path, "/") || strings.Contains(u.Path[1:], "/") {
			return fail()
		}
		p.Database = u.Path[1:]
	}
	if port := u.Port(); port != "" {
		n, e := strconv.ParseUint(port, 10, 16)
		if e != nil || n == 0 {
			return fail()
		}
		p.Port = uint16(n)
	}
	secret := ""
	if u.User != nil {
		p.Username = u.User.Username()
		if value, ok := u.User.Password(); ok {
			secret = value
			p.ChromaOptions.Auth = "token"
		}
	}
	options, e := url.ParseQuery(u.RawQuery)
	if e != nil {
		return fail()
	}
	for key, values := range options {
		if len(values) != 1 || values[0] == "" {
			return fail()
		}
		value := values[0]
		switch key {
		case "tenant":
			if u.User != nil {
				return fail()
			}
			p.Username = value
		case "database":
			if u.Path != "" && u.Path != "/" {
				return fail()
			}
			p.Database = value
		case "token":
			if u.User != nil {
				if _, ok := u.User.Password(); ok {
					return fail()
				}
			}
			secret = value
		case "auth":
			p.ChromaOptions.Auth = value
		case "sslmode":
			p.TLSMode = value
		case "ca_file":
			p.ChromaOptions.CAFile = value
		case "server_name":
			p.ChromaOptions.ServerName = value
		case "client_cert_file":
			p.ChromaOptions.ClientCertFile = value
		case "client_key_file":
			p.ChromaOptions.ClientKeyFile = value
		case "connect_timeout", "request_timeout":
			n, e := strconv.Atoi(value)
			if e != nil || n <= 0 || strconv.Itoa(n) != value {
				return fail()
			}
			if key == "connect_timeout" {
				p.ChromaOptions.ConnectTimeoutSeconds = n
			} else {
				p.ChromaOptions.RequestTimeoutSeconds = n
			}
		default:
			return fail()
		}
	}
	if secret != "" {
		if auth, ok := options["auth"]; ok && auth[0] != "token" {
			return fail()
		}
		p.ChromaOptions.Auth = "token"
	}
	p.Name = "ChromaDB · " + p.Host
	if len([]rune(p.Name)) > 120 {
		p.Name = string([]rune(p.Name)[:120])
	}
	p, e = NormalizeProfile(p)
	if e != nil {
		return fail()
	}
	cfg, e := ChromaProfileConfig(p)
	if e != nil || secret != "" && ValidateChromaCredential(cfg, secret) != nil {
		return fail()
	}
	return URIImport{Profile: p, Password: secret}, nil
}
