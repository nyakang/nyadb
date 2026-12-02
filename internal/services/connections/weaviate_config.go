package connections

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// WeaviateConfig is an internal native HTTP target. Authentication secrets are
// passed separately; public profiles and TLS policies are not published here.
type WeaviateConfig struct {
	Endpoint, Auth                               string
	ConnectTimeoutSeconds, RequestTimeoutSeconds int
}

func NormalizeWeaviateConfig(c WeaviateConfig) (WeaviateConfig, error) {
	if len(c.Endpoint) > 4096 || !utf8.ValidString(c.Endpoint) || strings.IndexFunc(c.Endpoint, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return c, ErrInvalid
	}
	u, e := url.Parse(c.Endpoint)
	if e != nil || u.Scheme != "http" || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") {
		return c, ErrInvalid
	}
	if p := u.Port(); p != "" {
		n, e := strconv.Atoi(p)
		if e != nil || n < 1 || n > 65535 {
			return c, ErrInvalid
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return c, ErrInvalid
	}
	c.Endpoint = strings.TrimRight(c.Endpoint, "/")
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

func ValidateWeaviateCredential(c WeaviateConfig, secret string) error {
	if c.Auth != "none" && c.Auth != "token" || len(secret) > 4096 || c.Auth == "none" && secret != "" || c.Auth == "token" && secret == "" {
		return ErrInvalid
	}
	for _, r := range secret {
		if r < 33 || r > 126 {
			return ErrInvalid
		}
	}
	return nil
}
