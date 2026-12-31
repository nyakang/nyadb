package connections

import (
	"encoding/hex"
	"net"
	"regexp"
	"strings"
)

type managedJDBCServer struct {
	Host, Database, Username                   string
	Port                                       int
	DriverVersion, DriverSHA256                string
	ConnectTimeoutSeconds, QueryTimeoutSeconds int
}

var jdbcPackageVersion = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

func normalizeJDBCServer(c managedJDBCServer, port int, databaseName *regexp.Regexp, draft bool) (managedJDBCServer, error) {
	if c.Port == 0 {
		c.Port = port
	}
	if c.ConnectTimeoutSeconds == 0 {
		c.ConnectTimeoutSeconds = 30
	}
	if c.Port < 1 || c.Port > 65535 || c.ConnectTimeoutSeconds < 1 || c.ConnectTimeoutSeconds > 300 || c.QueryTimeoutSeconds < 0 || c.QueryTimeoutSeconds > 3600 {
		return c, ErrInvalid
	}
	// The agent constructs the JDBC URL from host, port and database. No user-supplied
	// properties, alternate URL or credentials may enter that address.
	if c.Host == "" || !validEngineText(c.Host, 253) || strings.ContainsAny(c.Host, " ;=/\\@?#%[]") || strings.Contains(c.Host, ":") && net.ParseIP(c.Host) == nil || !databaseName.MatchString(c.Database) || strings.TrimSpace(c.Username) == "" || !validEngineText(c.Username, 128) {
		return c, ErrInvalid
	}
	c.Database = strings.ToUpper(c.Database)
	if draft && c.DriverVersion == "" && c.DriverSHA256 == "" {
		return c, nil
	}
	if !jdbcPackageVersion.MatchString(c.DriverVersion) || len(c.DriverSHA256) != 64 || strings.ToLower(c.DriverSHA256) != c.DriverSHA256 {
		return c, ErrInvalid
	}
	if _, err := hex.DecodeString(c.DriverSHA256); err != nil {
		return c, ErrInvalid
	}
	return c, nil
}
