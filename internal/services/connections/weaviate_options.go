package connections

import (
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// WeaviateOptions stores versioned transport and authentication policy only.
// Weaviate is connection scoped; Username and Database remain empty.
// Native token credentials remain outside the persisted profile.
type WeaviateOptions struct {
	Version               int    `json:"version"`
	Auth                  string `json:"auth"`
	CAFile                string `json:"ca_file,omitempty"`
	ServerName            string `json:"server_name,omitempty"`
	ClientCertFile        string `json:"client_cert_file,omitempty"`
	ClientKeyFile         string `json:"client_key_file,omitempty"`
	ConnectTimeoutSeconds int    `json:"connect_timeout_seconds"`
	RequestTimeoutSeconds int    `json:"request_timeout_seconds"`
}

func DefaultWeaviateOptions() WeaviateOptions {
	return WeaviateOptions{Version: 1, Auth: "none", ConnectTimeoutSeconds: 10, RequestTimeoutSeconds: 40}
}
func NormalizeWeaviateOptions(o WeaviateOptions) (WeaviateOptions, error) {
	if o == (WeaviateOptions{}) {
		o = DefaultWeaviateOptions()
	}
	if o.Version != 1 || (o.Auth != "none" && o.Auth != "token") || o.ConnectTimeoutSeconds < 1 || o.RequestTimeoutSeconds < 1 {
		return o, ErrInvalid
	}
	c, e := NormalizeWeaviateConfig(WeaviateConfig{Endpoint: "https://localhost:8080", Auth: o.Auth, TLSMode: "verify-full", CAFile: o.CAFile, ServerName: o.ServerName, ClientCertFile: o.ClientCertFile, ClientKeyFile: o.ClientKeyFile, ConnectTimeoutSeconds: o.ConnectTimeoutSeconds, RequestTimeoutSeconds: o.RequestTimeoutSeconds})
	if e != nil {
		return o, e
	}
	o.Auth = c.Auth
	o.ConnectTimeoutSeconds, o.RequestTimeoutSeconds = c.ConnectTimeoutSeconds, c.RequestTimeoutSeconds
	return o, nil
}
func WeaviateProfileConfig(p Profile) (WeaviateConfig, error) {
	if p.Kind != Weaviate || p.MySQLAdvanced != (MySQLAdvanced{}) || p.Username != "" || p.Database != "" || p.Host == "" || p.Port == 0 || strings.ContainsAny(p.Host, "@/?!#\\, \t\r\n") || strings.Contains(p.Host, ":") && net.ParseIP(p.Host) == nil || p.TLSMode != "disable" && p.TLSMode != "verify-full" && p.TLSMode != "require" {
		return WeaviateConfig{}, ErrInvalid
	}
	o, e := NormalizeWeaviateOptions(p.WeaviateOptions)
	if e != nil {
		return WeaviateConfig{}, e
	}
	scheme := "https"
	if p.TLSMode == "disable" {
		scheme = "http"
	}
	return NormalizeWeaviateConfig(WeaviateConfig{Endpoint: scheme + "://" + net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))), Auth: o.Auth, TLSMode: p.TLSMode, CAFile: o.CAFile, ServerName: o.ServerName, ClientCertFile: o.ClientCertFile, ClientKeyFile: o.ClientKeyFile, ConnectTimeoutSeconds: o.ConnectTimeoutSeconds, RequestTimeoutSeconds: o.RequestTimeoutSeconds})
}
func normalizeWeaviateProfile(p Profile) (Profile, error) {
	o, e := NormalizeWeaviateOptions(p.WeaviateOptions)
	if e != nil {
		return p, e
	}
	p.WeaviateOptions = o
	_, e = WeaviateProfileConfig(p)
	if e != nil {
		return p, e
	}
	return p, nil
}
func ParseWeaviateURI(raw string) (URIImport, error) {
	fail := func() (URIImport, error) { return URIImport{}, ErrURIOptions }
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 16<<10 || !utf8.ValidString(raw) || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return fail()
	}
	u, e := url.Parse(raw)
	if e != nil || !strings.EqualFold(u.Scheme, "weaviate") || u.Opaque != "" || u.Fragment != "" || strings.ContainsRune(raw, '#') || u.RawPath != "" || u.ForceQuery || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") {
		return fail()
	}
	p, _ := Defaults(Weaviate)
	p.Host = u.Hostname()
	if u.Path != "" && u.Path != "/" {
		return fail()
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
		if u.User.Username() != "" {
			return fail()
		}
		if value, ok := u.User.Password(); ok {
			secret = value
			p.WeaviateOptions.Auth = "token"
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
		case "token":
			if u.User != nil {
				if _, ok := u.User.Password(); ok {
					return fail()
				}
			}
			secret = value
		case "auth":
			p.WeaviateOptions.Auth = value
		case "sslmode":
			p.TLSMode = value
		case "ca_file":
			p.WeaviateOptions.CAFile = value
		case "server_name":
			p.WeaviateOptions.ServerName = value
		case "client_cert_file":
			p.WeaviateOptions.ClientCertFile = value
		case "client_key_file":
			p.WeaviateOptions.ClientKeyFile = value
		case "connect_timeout", "request_timeout":
			n, e := strconv.Atoi(value)
			if e != nil || n <= 0 || strconv.Itoa(n) != value {
				return fail()
			}
			if key == "connect_timeout" {
				p.WeaviateOptions.ConnectTimeoutSeconds = n
			} else {
				p.WeaviateOptions.RequestTimeoutSeconds = n
			}
		default:
			return fail()
		}
	}
	if secret != "" {
		if auth, ok := options["auth"]; ok && auth[0] != "token" {
			return fail()
		}
		p.WeaviateOptions.Auth = "token"
	}
	p.Name = "Weaviate · " + p.Host
	if len([]rune(p.Name)) > 120 {
		p.Name = string([]rune(p.Name)[:120])
	}
	p, e = NormalizeProfile(p)
	if e != nil {
		return fail()
	}
	cfg, e := WeaviateProfileConfig(p)
	if e != nil || secret != "" && ValidateWeaviateCredential(cfg, secret) != nil {
		return fail()
	}
	return URIImport{Profile: p, Password: secret}, nil
}
