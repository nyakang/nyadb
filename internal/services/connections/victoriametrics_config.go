package connections

import (
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// VictoriaMetricsConfig is a normalized native HTTP(S) target without credentials.
type VictoriaMetricsConfig struct {
	Endpoint, Auth, Username, APIPath, Lookback  string
	TLSMode, CAFile, ServerName                  string
	ConnectTimeoutSeconds, RequestTimeoutSeconds int
}

func NormalizeVictoriaMetricsConfig(c VictoriaMetricsConfig) (VictoriaMetricsConfig, error) {
	for _, value := range []string{c.Endpoint, c.Auth, c.Username, c.APIPath, c.Lookback, c.TLSMode, c.CAFile, c.ServerName} {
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
	if c.Auth != "none" && c.Auth != "basic" {
		return c, ErrInvalid
	}
	if c.Auth == "none" && c.Username != "" || c.Auth == "basic" && (c.Username == "" || strings.Contains(c.Username, ":")) {
		return c, ErrInvalid
	}
	if c.APIPath == "" {
		c.APIPath = "/prometheus"
	}
	if !strings.HasPrefix(c.APIPath, "/") || strings.ContainsAny(c.APIPath, "%?#\\") {
		return c, ErrInvalid
	}
	if c.APIPath != "/" {
		c.APIPath = strings.TrimSuffix(c.APIPath, "/")
		segments := strings.Split(c.APIPath[1:], "/")
		for i, segment := range segments {
			// Native cluster routes qualify an account and optional project.
			if strings.Contains(segment, ":") {
				if i == 0 || segments[i-1] != "select" || i+1 >= len(segments) || segments[i+1] != "prometheus" {
					return c, ErrInvalid
				}
				ids := strings.Split(segment, ":")
				if len(ids) != 2 {
					return c, ErrInvalid
				}
				for _, id := range ids {
					v, e := strconv.ParseUint(id, 10, 32)
					if e != nil || strconv.FormatUint(v, 10) != id {
						return c, ErrInvalid
					}
				}
				continue
			}
			if segment == "" || segment == "." || segment == ".." {
				return c, ErrInvalid
			}
			for _, r := range segment {
				if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.') {
					return c, ErrInvalid
				}
			}
		}
	}
	if c.Lookback == "" {
		c.Lookback = "1h"
	}
	if !ValidVictoriaMetricsLookback(c.Lookback) {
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

func ValidateVictoriaMetricsCredential(c VictoriaMetricsConfig, secret string) error {
	if c.Auth != "none" && c.Auth != "basic" || len(secret) > 4096 || !utf8.ValidString(secret) || strings.IndexFunc(secret, unicode.IsControl) >= 0 || c.Auth == "none" && secret != "" || c.Auth == "basic" && secret == "" {
		return ErrInvalid
	}
	return nil
}
func ValidVictoriaMetricsLookback(v string) bool {
	i := 0
	for i < len(v) && v[i] >= '0' && v[i] <= '9' {
		i++
	}
	if i == 0 || i == len(v) {
		return false
	}
	n, e := strconv.ParseUint(v[:i], 10, 64)
	if e != nil || n == 0 {
		return false
	}
	switch v[i:] {
	case "ms", "s", "m", "h", "d", "w", "y":
		return true
	}
	return false
}
