package connections

import (
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// InfluxDBConfig is a normalized native HTTP(S) target without credentials.
type InfluxDBConfig struct {
	Version                                      int
	Username, Organization                       string
	Endpoint, Auth, Database, APIPath, URLParams string
	TLSMode, CAFile, ServerName                  string
	ConnectTimeoutSeconds, RequestTimeoutSeconds int
}

func NormalizeInfluxDBConfig(c InfluxDBConfig) (InfluxDBConfig, error) {
	// Reference CA paths ignore surrounding whitespace and blank-only values.
	c.CAFile = strings.TrimSpace(c.CAFile)
	for _, value := range []string{c.Endpoint, c.Auth, c.Username, c.Organization, c.Database, c.APIPath, c.URLParams, c.TLSMode, c.CAFile, c.ServerName} {
		if len(value) > 4096 || !utf8.ValidString(value) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return c, ErrInvalid
		}
	}
	u, e := url.Parse(c.Endpoint)
	// Certificate validation is explicit; an https endpoint defaults to verify-full.
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || u.RawPath != "" || strings.IndexFunc(c.Endpoint, unicode.IsSpace) >= 0 {
		return c, ErrInvalid
	}
	if port := u.Port(); port != "" {
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 {
			return c, ErrInvalid
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return c, ErrInvalid
	}
	if u.Path != "" && u.Path != "/" {
		return c, ErrInvalid
	}
	c.Endpoint = strings.TrimRight(c.Endpoint, "/")
	if c.TLSMode == "" {
		if u.Scheme == "https" {
			c.TLSMode = "verify-full"
		} else {
			c.TLSMode = "disable"
		}
	}
	switch c.TLSMode {
	case "disable":
		if u.Scheme != "http" || c.CAFile != "" || c.ServerName != "" {
			return c, ErrInvalid
		}
	case "verify-full", "require":
		if u.Scheme != "https" {
			return c, ErrInvalid
		}
		if c.TLSMode == "require" && (c.CAFile != "" || c.ServerName != "") {
			return c, ErrInvalid
		}
	default:
		return c, ErrInvalid
	}
	if c.ServerName != "" && net.ParseIP(c.ServerName) == nil {
		if len(c.ServerName) > 253 {
			return c, ErrInvalid
		}
		for _, label := range strings.Split(c.ServerName, ".") {
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				return c, ErrInvalid
			}
			for _, ch := range label {
				if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-') {
					return c, ErrInvalid
				}
			}
		}
	}

	if c.Auth == "" {
		c.Auth = "none"
	}
	if c.Version != 1 && c.Version != 2 || c.Auth != "none" && c.Auth != "basic" && c.Auth != "token" {
		return c, ErrInvalid
	}
	if c.Version == 1 && (c.Organization != "" || c.Auth == "token") || c.Version == 2 && (c.Auth != "token" || c.Organization == "" || c.Username != "") || c.Auth == "basic" && (c.Username == "" || strings.Contains(c.Username, ":")) || c.Auth == "none" && c.Username != "" || strings.TrimSpace(c.Organization) != c.Organization {
		return c, ErrInvalid
	}
	if c.Database != strings.TrimSpace(c.Database) {
		return c, ErrInvalid
	}
	if c.APIPath == "/" {
		c.APIPath = ""
	}
	if c.APIPath != "" {
		if !strings.HasPrefix(c.APIPath, "/") || strings.ContainsAny(c.APIPath, "%?#\\") {
			return c, ErrInvalid
		}
		c.APIPath = strings.TrimSuffix(c.APIPath, "/")
		for _, part := range strings.Split(c.APIPath[1:], "/") {
			if part == "" || part == "." || part == ".." {
				return c, ErrInvalid
			}
			for _, r := range part {
				if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.') {
					return c, ErrInvalid
				}
			}
		}
	}
	params, e := url.ParseQuery(c.URLParams)
	if e != nil || strings.ContainsAny(c.URLParams, "#?") {
		return c, ErrInvalid
	}
	for key, values := range params {
		if key == "" || len(values) != 1 {
			return c, ErrInvalid
		}
		switch strings.ToLower(key) {
		case "db", "database", "q", "query", "format", "token", "password", "username", "authorization", "u", "p", "org", "orgid", "bucket", "bucketid", "chunked", "chunk_size", "limit", "offset", "type", "dialect":
			return c, ErrInvalid
		}
		for _, text := range []string{key, values[0]} {
			if !utf8.ValidString(text) || strings.IndexFunc(text, unicode.IsControl) >= 0 {
				return c, ErrInvalid
			}
		}
	}
	c.URLParams = params.Encode()
	if c.ConnectTimeoutSeconds == 0 {
		c.ConnectTimeoutSeconds = 10
	}
	if c.RequestTimeoutSeconds == 0 {
		c.RequestTimeoutSeconds = 40
	}
	if c.ConnectTimeoutSeconds < 1 || c.ConnectTimeoutSeconds > 120 || c.RequestTimeoutSeconds < 1 || c.RequestTimeoutSeconds > 600 {
		return c, ErrInvalid
	}
	return c, nil
}

func ValidateInfluxDBCredential(c InfluxDBConfig, secret string) error {
	if _, err := NormalizeInfluxDBConfig(c); err != nil {
		return err
	}
	if len(secret) > 4096 || !utf8.ValidString(secret) || strings.IndexFunc(secret, unicode.IsControl) >= 0 || c.Auth == "none" && secret != "" || c.Auth == "token" && (secret == "" || strings.IndexFunc(secret, func(r rune) bool { return r <= 32 || r > 126 }) >= 0) {
		return ErrInvalid
	}
	return nil
}
