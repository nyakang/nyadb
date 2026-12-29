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

// HBaseOptions controls the native HBase REST bridge. Credentials are supplied
// by the vault and are never persisted in this option value.
type HBaseOptions struct {
	Version               int    `json:"version"`
	ConnectTimeoutSeconds int    `json:"connect_timeout_seconds"`
	QueryTimeoutSeconds   int    `json:"query_timeout_seconds"`
	ReadOnly              bool   `json:"read_only,omitempty"`
	CAFile                string `json:"ca_file,omitempty"`
	ClientCertFile        string `json:"client_cert_file,omitempty"`
	ClientKeyFile         string `json:"client_key_file,omitempty"`
	ServerName            string `json:"server_name,omitempty"`
	InsecureSkipVerify    bool   `json:"insecure_skip_verify,omitempty"`
}

func DefaultHBaseOptions() HBaseOptions {
	return HBaseOptions{Version: 1, ConnectTimeoutSeconds: 10, QueryTimeoutSeconds: 60}
}
func NormalizeHBaseOptions(o HBaseOptions) (HBaseOptions, error) {
	if o.Version == 0 {
		d := DefaultHBaseOptions()
		if o.ConnectTimeoutSeconds == 0 {
			o.ConnectTimeoutSeconds = d.ConnectTimeoutSeconds
		}
		if o.QueryTimeoutSeconds == 0 {
			o.QueryTimeoutSeconds = d.QueryTimeoutSeconds
		}
		o.Version = 1
	}
	if o.Version != 1 || o.ConnectTimeoutSeconds < 1 || o.ConnectTimeoutSeconds > 300 || o.QueryTimeoutSeconds < 1 || o.QueryTimeoutSeconds > 3600 {
		return o, fmt.Errorf("%w: invalid HBase options", ErrInvalid)
	}
	return o, nil
}
func normalizeHBaseProfile(p Profile) (Profile, error) {
	var err error
	p.HBaseOptions, err = NormalizeHBaseOptions(p.HBaseOptions)
	if err != nil {
		return p, err
	}
	p.TLSMode = strings.ToLower(p.TLSMode)
	if p.TLSMode == "" {
		p.TLSMode = "disable"
	}
	if len(p.HBaseOptions.CAFile) > 4096 || len(p.HBaseOptions.ClientCertFile) > 4096 || len(p.HBaseOptions.ClientKeyFile) > 4096 || len(p.HBaseOptions.ServerName) > 253 || strings.ContainsAny(p.HBaseOptions.ServerName, "@/?#!\\ \t\r\n") || p.Host == "" || len(p.Host) > 253 || strings.ContainsAny(p.Host, "@/?#!\\ \t\r\n") || strings.Contains(p.Host, ":") && net.ParseIP(p.Host) == nil || p.Port == 0 || p.TLSMode != "disable" && p.TLSMode != "require" && p.TLSMode != "verify-full" || p.TLSMode == "disable" && (p.HBaseOptions.CAFile != "" || p.HBaseOptions.ClientCertFile != "" || p.HBaseOptions.ClientKeyFile != "" || p.HBaseOptions.ServerName != "" || p.HBaseOptions.InsecureSkipVerify) || p.TLSMode == "verify-full" && p.HBaseOptions.InsecureSkipVerify || (p.HBaseOptions.ClientCertFile == "") != (p.HBaseOptions.ClientKeyFile == "") || !utf8.ValidString(p.Username) || strings.IndexFunc(p.Username, unicode.IsControl) >= 0 || len(p.Username) > 256 {
		return p, fmt.Errorf("%w: invalid HBase profile", ErrInvalid)
	}
	return p, nil
}
func parseHBaseURI(u *url.URL) (URIImport, error) {
	p, _ := Defaults(HBase)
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
	password := ""
	if u.User != nil {
		p.Username = u.User.Username()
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
			p.HBaseOptions.ReadOnly = v[0] == "true"
		case "ssl", "tls", "useSSL", "use_ssl":
			if v[0] != "true" && v[0] != "false" {
				return URIImport{}, ErrURIOptions
			}
			if v[0] == "true" {
				p.TLSMode = "require"
			} else {
				p.TLSMode = "disable"
			}
		case "tls_mode", "sslmode":
			if v[0] != "disable" && v[0] != "require" && v[0] != "verify-full" {
				return URIImport{}, ErrURIOptions
			}
			p.TLSMode = v[0]
		case "insecure_skip_verify":
			if v[0] != "true" && v[0] != "false" {
				return URIImport{}, ErrURIOptions
			}
			p.HBaseOptions.InsecureSkipVerify = v[0] == "true"
		case "ca_file", "ca_cert_path":
			p.HBaseOptions.CAFile = v[0]
		case "client_cert_file", "client_cert_path":
			p.HBaseOptions.ClientCertFile = v[0]
		case "client_key_file", "client_key_path":
			p.HBaseOptions.ClientKeyFile = v[0]
		case "server_name":
			p.HBaseOptions.ServerName = v[0]
		case "connect_timeout", "query_timeout":
			n, e := strconv.Atoi(v[0])
			if e != nil {
				return URIImport{}, ErrURIOptions
			}
			if k == "connect_timeout" {
				p.HBaseOptions.ConnectTimeoutSeconds = n
			} else {
				p.HBaseOptions.QueryTimeoutSeconds = n
			}
		default:
			return URIImport{}, ErrURIOptions
		}
	}
	p.Name = "Apache HBase · " + p.Host
	p, e = NormalizeProfile(p)
	if e != nil {
		return URIImport{}, ErrURIOptions
	}
	return URIImport{Profile: p, Password: password}, nil
}
