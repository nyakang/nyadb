package connections

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// TursoOptions configures the libSQL HTTP pipeline. The bearer token is held
// by the credential vault and is never persisted in this value.
type TursoOptions struct {
	Version               int    `json:"version"`
	APIPath               string `json:"api_path"`
	ConnectTimeoutSeconds int    `json:"connect_timeout_seconds"`
	QueryTimeoutSeconds   int    `json:"query_timeout_seconds"`
	ReadOnly              bool   `json:"read_only,omitempty"`
}

func DefaultTursoOptions() TursoOptions {
	return TursoOptions{Version: 1, APIPath: "/v2/pipeline", ConnectTimeoutSeconds: 10, QueryTimeoutSeconds: 60}
}

func NormalizeTursoOptions(o TursoOptions) (TursoOptions, error) {
	d := DefaultTursoOptions()
	if o.Version == 0 {
		o.Version = d.Version
		if o.APIPath == "" {
			o.APIPath = d.APIPath
		}
		if o.ConnectTimeoutSeconds == 0 {
			o.ConnectTimeoutSeconds = d.ConnectTimeoutSeconds
		}
		if o.QueryTimeoutSeconds == 0 {
			o.QueryTimeoutSeconds = d.QueryTimeoutSeconds
		}
	}
	if o.Version != 1 || len(o.APIPath) > 256 || !strings.HasPrefix(o.APIPath, "/") || strings.ContainsAny(o.APIPath, "?#\r\n") || o.ConnectTimeoutSeconds < 1 || o.ConnectTimeoutSeconds > 300 || o.QueryTimeoutSeconds < 1 || o.QueryTimeoutSeconds > 3600 {
		return o, fmt.Errorf("%w: invalid Turso options", ErrInvalid)
	}
	return o, nil
}

func normalizeTursoProfile(p Profile) (Profile, error) {
	var err error
	p.TursoOptions, err = NormalizeTursoOptions(p.TursoOptions)
	if err != nil {
		return p, err
	}
	p.TLSMode = strings.ToLower(p.TLSMode)
	if p.TLSMode == "" {
		p.TLSMode = "require"
	}
	if p.Host == "" || len(p.Host) > 253 || strings.ContainsAny(p.Host, "@/?#!\\ \t\r\n") || strings.Contains(p.Host, ":") && net.ParseIP(p.Host) == nil || p.Port == 0 || (p.TLSMode != "disable" && p.TLSMode != "require") || !utf8.ValidString(p.Username) || strings.IndexFunc(p.Username, unicode.IsControl) >= 0 || len(p.Username) > 256 {
		return p, fmt.Errorf("%w: invalid Turso profile", ErrInvalid)
	}
	return p, nil
}

func parseTursoURI(u *url.URL) (URIImport, error) {
	p, _ := Defaults(Turso)
	p.Host = u.Hostname()
	if p.Host == "" || strings.HasSuffix(u.Host, ":") {
		return URIImport{}, ErrURIOptions
	}
	if port := u.Port(); port != "" {
		n, e := strconv.ParseUint(port, 10, 16)
		if e != nil || n == 0 {
			return URIImport{}, ErrURIOptions
		}
		p.Port = uint16(n)
	}
	if u.User != nil {
		p.Username = u.User.Username()
	}
	password := ""
	if u.User != nil {
		password, _ = u.User.Password()
	}
	if strings.Trim(u.Path, "/") != "" {
		return URIImport{}, ErrURIOptions
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil {
		return URIImport{}, ErrURIOptions
	}
	for k, v := range q {
		if len(v) != 1 {
			return URIImport{}, ErrURIOptions
		}
		switch k {
		case "read_only":
			if v[0] != "true" && v[0] != "false" {
				return URIImport{}, ErrURIOptions
			}
			p.TursoOptions.ReadOnly = v[0] == "true"
		case "connect_timeout", "query_timeout":
			n, e := strconv.Atoi(v[0])
			if e != nil {
				return URIImport{}, ErrURIOptions
			}
			if k == "connect_timeout" {
				p.TursoOptions.ConnectTimeoutSeconds = n
			} else {
				p.TursoOptions.QueryTimeoutSeconds = n
			}
		case "api_path":
			p.TursoOptions.APIPath = v[0]
		default:
			return URIImport{}, ErrURIOptions
		}
	}
	if u.Scheme == "turso" && u.Port() != "" && p.Port != 443 {
		p.TLSMode = "disable"
	}
	p.Name = "Turso · " + p.Host
	p, e = NormalizeProfile(p)
	if e != nil {
		return URIImport{}, ErrURIOptions
	}
	return URIImport{Profile: p, Password: password}, nil
}
