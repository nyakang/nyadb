package connections

import (
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MilvusOptions stores versioned transport and authentication policy only.
// Username and Database retain the native principal and database. Passwords
// remain outside the profile; password mode sends native Bearer user:password.
type MilvusOptions struct {
	Version               int    `json:"version"`
	Auth                  string `json:"auth"`
	CAFile                string `json:"ca_file,omitempty"`
	ServerName            string `json:"server_name,omitempty"`
	ClientCertFile        string `json:"client_cert_file,omitempty"`
	ClientKeyFile         string `json:"client_key_file,omitempty"`
	ConnectTimeoutSeconds int    `json:"connect_timeout_seconds"`
	RequestTimeoutSeconds int    `json:"request_timeout_seconds"`
}

func DefaultMilvusOptions() MilvusOptions {
	return MilvusOptions{Version: 1, Auth: "none", ConnectTimeoutSeconds: 10, RequestTimeoutSeconds: 40}
}
func NormalizeMilvusOptions(o MilvusOptions) (MilvusOptions, error) {
	if o == (MilvusOptions{}) {
		o = DefaultMilvusOptions()
	}
	if o.Version != 1 || (o.Auth != "none" && o.Auth != "password") || o.ConnectTimeoutSeconds < 1 || o.RequestTimeoutSeconds < 1 {
		return o, ErrInvalid
	}
	c, e := NormalizeMilvusConfig(MilvusConfig{Endpoint: "https://localhost:19530", TLSMode: "verify-full", CAFile: o.CAFile, ServerName: o.ServerName, ClientCertFile: o.ClientCertFile, ClientKeyFile: o.ClientKeyFile, ConnectTimeoutSeconds: o.ConnectTimeoutSeconds, RequestTimeoutSeconds: o.RequestTimeoutSeconds})
	if e != nil {
		return o, e
	}
	o.ConnectTimeoutSeconds, o.RequestTimeoutSeconds = c.ConnectTimeoutSeconds, c.RequestTimeoutSeconds
	return o, nil
}
func MilvusProfileConfig(p Profile) (MilvusConfig, error) {
	if p.Kind != Milvus || p.MySQLAdvanced != (MySQLAdvanced{}) || p.Host == "" || p.Port == 0 || strings.ContainsAny(p.Host, "@/?!#\\, \t\r\n") || strings.Contains(p.Host, ":") && net.ParseIP(p.Host) == nil || p.TLSMode != "disable" && p.TLSMode != "verify-full" && p.TLSMode != "require" {
		return MilvusConfig{}, ErrInvalid
	}
	o, e := NormalizeMilvusOptions(p.MilvusOptions)
	if e != nil {
		return MilvusConfig{}, e
	}
	if o.Auth == "none" && strings.TrimSpace(p.Username) != "" || o.Auth == "password" && strings.TrimSpace(p.Username) == "" {
		return MilvusConfig{}, ErrInvalid
	}
	scheme := "https"
	if p.TLSMode == "disable" {
		scheme = "http"
	}
	return NormalizeMilvusConfig(MilvusConfig{Endpoint: scheme + "://" + net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))), Username: p.Username, Database: p.Database, TLSMode: p.TLSMode, CAFile: o.CAFile, ServerName: o.ServerName, ClientCertFile: o.ClientCertFile, ClientKeyFile: o.ClientKeyFile, ConnectTimeoutSeconds: o.ConnectTimeoutSeconds, RequestTimeoutSeconds: o.RequestTimeoutSeconds})
}
func normalizeMilvusProfile(p Profile) (Profile, error) {
	o, e := NormalizeMilvusOptions(p.MilvusOptions)
	if e != nil {
		return p, e
	}
	p.MilvusOptions = o
	c, e := MilvusProfileConfig(p)
	if e != nil {
		return p, e
	}
	p.Username, p.Database = c.Username, c.Database
	return p, nil
}
func ParseMilvusURI(raw string) (URIImport, error) {
	fail := func() (URIImport, error) { return URIImport{}, ErrURIOptions }
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 16<<10 || !utf8.ValidString(raw) || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return fail()
	}
	u, e := url.Parse(raw)
	if e != nil || !strings.EqualFold(u.Scheme, "milvus") || u.Opaque != "" || u.Fragment != "" || strings.ContainsRune(raw, '#') || u.RawPath != "" || u.ForceQuery || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") {
		return fail()
	}
	p, _ := Defaults(Milvus)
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
		p.Username = strings.TrimSpace(u.User.Username())
		if p.Username != "" {
			p.MilvusOptions.Auth = "password"
			secret, _ = u.User.Password()
		}
		// Blank username suppresses native authentication. Do not retain an
		// unused password from an anonymous URI in the editor or vault.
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
		case "sslmode":
			p.TLSMode = value
		case "ca_file":
			p.MilvusOptions.CAFile = value
		case "server_name":
			p.MilvusOptions.ServerName = value
		case "client_cert_file":
			p.MilvusOptions.ClientCertFile = value
		case "client_key_file":
			p.MilvusOptions.ClientKeyFile = value
		case "connect_timeout", "request_timeout":
			n, e := strconv.Atoi(value)
			if e != nil || n <= 0 || strconv.Itoa(n) != value {
				return fail()
			}
			if key == "connect_timeout" {
				p.MilvusOptions.ConnectTimeoutSeconds = n
			} else {
				p.MilvusOptions.RequestTimeoutSeconds = n
			}
		default:
			return fail()
		}
	}
	p.Name = "Milvus · " + p.Host
	if len([]rune(p.Name)) > 120 {
		p.Name = string([]rune(p.Name)[:120])
	}
	p, e = NormalizeProfile(p)
	if e != nil {
		return fail()
	}
	cfg, e := MilvusProfileConfig(p)
	if e != nil || secret != "" && ValidateMilvusCredential(cfg, secret) != nil {
		return fail()
	}
	return URIImport{Profile: p, Password: secret}, nil
}
