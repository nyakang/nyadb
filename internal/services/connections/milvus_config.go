package connections

import (
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MilvusConfig is a normalized native HTTP(S) target without credentials.
type MilvusConfig struct {
	Endpoint, Username, Database                               string
	TLSMode, CAFile, ClientCertFile, ClientKeyFile, ServerName string
	ConnectTimeoutSeconds, RequestTimeoutSeconds               int
}

func NormalizeMilvusConfig(c MilvusConfig) (MilvusConfig, error) {
	c.Username = strings.TrimSpace(c.Username)
	c.Database = strings.TrimSpace(c.Database)
	if c.Database == "" {
		c.Database = "default"
	}
	for _, value := range []string{c.Endpoint, c.Username, c.Database, c.TLSMode, c.CAFile, c.ClientCertFile, c.ClientKeyFile, c.ServerName} {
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
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." || strings.ContainsAny(part, "%\\") {
			return c, ErrInvalid
		}
	}
	if strings.Contains(u.Path, "//") || strings.Contains(c.Username, ":") || len(c.Username) > 256 || len(c.Database) > 255 {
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
		if u.Scheme != "http" || c.CAFile != "" || c.ClientCertFile != "" || c.ClientKeyFile != "" || c.ServerName != "" {
			return c, ErrInvalid
		}
	case "verify-full", "require":
		if u.Scheme != "https" || (c.ClientCertFile == "") != (c.ClientKeyFile == "") {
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

// A blank username intentionally suppresses authentication, as in the reference.
// A password is kept outside this credential-free configuration.
func ValidateMilvusCredential(c MilvusConfig, secret string) error {
	if len(secret) > 4096 || !utf8.ValidString(secret) || strings.IndexFunc(secret, unicode.IsControl) >= 0 {
		return ErrInvalid
	}
	return nil
}
