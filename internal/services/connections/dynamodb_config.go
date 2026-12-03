package connections

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DynamoDBConfig contains an explicit endpoint and signing scope, never secrets.
// A region does not imply that a custom endpoint implements AWS authentication.
type DynamoDBConfig struct {
	Endpoint, Region, AccessKeyID                string
	TLSMode, CAFile, ServerName                  string
	ConnectTimeoutSeconds, RequestTimeoutSeconds int
}

func NormalizeDynamoDBConfig(c DynamoDBConfig) (DynamoDBConfig, error) {
	c.Region = strings.TrimSpace(c.Region)
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	for _, s := range []string{c.Endpoint, c.Region, c.AccessKeyID, c.TLSMode, c.CAFile, c.ServerName} {
		if len(s) > 4096 || !utf8.ValidString(s) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
			return c, ErrInvalid
		}
	}
	if len(c.Region) > 64 || c.AccessKeyID == "" || len(c.AccessKeyID) > 256 {
		return c, ErrInvalid
	}
	for _, ch := range c.Region {
		if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-') {
			return c, ErrInvalid
		}
	}
	for _, ch := range c.AccessKeyID {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9') {
			return c, ErrInvalid
		}
	}
	u, e := url.Parse(c.Endpoint)
	if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" || (u.Path != "" && u.Path != "/") || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(c.Endpoint, "#?\\") || strings.IndexFunc(c.Endpoint, unicode.IsSpace) >= 0 {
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
	c.Endpoint = strings.TrimSuffix(c.Endpoint, "/")
	if c.TLSMode == "" {
		c.TLSMode = "disable"
		if u.Scheme == "https" {
			c.TLSMode = "verify-full"
		}
	}
	if c.TLSMode == "disable" {
		if u.Scheme != "http" || c.CAFile != "" || c.ServerName != "" {
			return c, ErrInvalid
		}
	} else if c.TLSMode != "verify-full" || u.Scheme != "https" {
		return c, ErrInvalid
	}
	if strings.ContainsAny(c.ServerName, "/@?#\\: \t\r\n") {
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

func ValidateDynamoDBSecrets(secret, token string) error {
	if secret == "" || len(secret) > 4096 || len(token) > 16384 {
		return ErrInvalid
	}
	for _, s := range []string{secret, token} {
		if !utf8.ValidString(s) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
			return ErrInvalid
		}
	}
	return nil
}
