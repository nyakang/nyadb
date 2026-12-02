package connections

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ChromaConfig is an internal HTTP API v2 target, without credentials. It does
// not register a product. Tenant/database names remain original native names.
type ChromaConfig struct {
	Endpoint, Tenant, Database, Auth             string
	ConnectTimeoutSeconds, RequestTimeoutSeconds int
}

func NormalizeChromaConfig(c ChromaConfig) (ChromaConfig, error) {
	for _, value := range []string{c.Endpoint, c.Tenant, c.Database, c.Auth} {
		if len(value) > 4096 || !utf8.ValidString(value) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return c, ErrInvalid
		}
	}
	u, e := url.Parse(c.Endpoint)
	// Other transports require their own original server acceptance.
	if e != nil || u.Scheme != "http" || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || u.RawPath != "" || strings.IndexFunc(c.Endpoint, unicode.IsSpace) >= 0 {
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
	if c.Tenant == "" {
		c.Tenant = "default_tenant"
	}
	if c.Database == "" {
		c.Database = "default_database"
	}
	for _, name := range []string{c.Tenant, c.Database} {
		if len(name) > 255 || name == "." || name == ".." || strings.ContainsAny(name, "/\\%?#") {
			return c, ErrInvalid
		}
	}
	if c.Auth == "" {
		c.Auth = "none"
	}
	if c.Auth != "none" && c.Auth != "token" {
		return c, ErrInvalid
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

func ValidateChromaCredential(c ChromaConfig, secret string) error {
	if c.Auth != "none" && c.Auth != "token" || len(secret) > 4096 || c.Auth == "none" && secret != "" || c.Auth == "token" && secret == "" {
		return ErrInvalid
	}
	for _, ch := range secret {
		if ch < 33 || ch > 126 {
			return ErrInvalid
		}
	}
	return nil
}
