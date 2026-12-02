package connections

import (
	"encoding/hex"
	"net"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// FirebirdManagedConfig is an internal adapter configuration. Public profiles,
// chooser entries and URI import are published only after workspace acceptance.
// Database is the original server path/alias. Credentials are supplied at open.
type FirebirdManagedConfig struct {
	Host, Database, Username, Role, Charset, DataCharset string
	Port, SQLDialect                                     int
	DriverVersion, DriverSHA256                          string
	ConnectTimeoutSeconds, QueryTimeoutSeconds           int
	MaxConnections, MetadataReserve, PoolWaitMillis      int
}

var firebirdPackageVersion = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
var firebirdCharset = regexp.MustCompile(`^[a-zA-Z0-9_]{1,32}$`)

func NormalizeFirebirdManagedConfig(c FirebirdManagedConfig) (FirebirdManagedConfig, error) {
	if c.Port == 0 {
		c.Port = 3050
	}
	if err := validateFirebirdTarget(c); err != nil {
		return c, err
	}
	if c.SQLDialect == 0 {
		c.SQLDialect = 3
	}
	if c.Charset == "" {
		c.Charset = "UTF8"
	}
	c.Charset = strings.ToUpper(c.Charset)
	if !firebirdCharset.MatchString(c.Charset) {
		return c, ErrInvalid
	}
	if c.DataCharset != "" {
		switch strings.ToUpper(c.DataCharset) {
		case "GBK", "GB18030", "BIG5":
			c.DataCharset = strings.ToUpper(c.DataCharset)
		default:
			return c, ErrInvalid
		}
	}
	if !firebirdPackageVersion.MatchString(c.DriverVersion) || len(c.DriverSHA256) != 64 || strings.ToLower(c.DriverSHA256) != c.DriverSHA256 {
		return c, ErrInvalid
	}
	if _, err := hex.DecodeString(c.DriverSHA256); err != nil {
		return c, ErrInvalid
	}
	if c.ConnectTimeoutSeconds == 0 {
		c.ConnectTimeoutSeconds = 30
	}
	if c.MaxConnections == 0 {
		c.MaxConnections = 4
	}
	if c.MetadataReserve == 0 {
		c.MetadataReserve = 1
	}
	if c.PoolWaitMillis == 0 {
		c.PoolWaitMillis = 5000
	}
	if c.Port < 1 || c.Port > 65535 || c.SQLDialect != 1 && c.SQLDialect != 3 || c.ConnectTimeoutSeconds < 1 || c.ConnectTimeoutSeconds > 300 || c.QueryTimeoutSeconds < 0 || c.QueryTimeoutSeconds > 3600 || c.MaxConnections < 2 || c.MaxConnections > 16 || c.MetadataReserve < 1 || c.MetadataReserve >= c.MaxConnections || c.PoolWaitMillis < 250 || c.PoolWaitMillis > 300000 {
		return c, ErrInvalid
	}
	return c, nil
}

func validateFirebirdTarget(c FirebirdManagedConfig) error {
	for _, value := range []string{c.Host, c.Database, c.Username, c.Role} {
		if !utf8.ValidString(value) || len(value) > 4096 || strings.ContainsFunc(value, unicode.IsControl) {
			return ErrInvalid
		}
	}
	if c.Host == "" || strings.ContainsAny(c.Host, "/\\?#@%[] ") || strings.ContainsRune(c.Host, ':') && net.ParseIP(c.Host) == nil || c.Database == "" || strings.TrimSpace(c.Database) != c.Database || strings.ContainsAny(c.Database, "?&#;\x00") || c.Username == "" || len(c.Username) > 255 || len(c.Role) > 255 {
		return ErrInvalid
	}
	if c.Port < 1 || c.Port > 65535 {
		return ErrInvalid
	}
	return nil
}
