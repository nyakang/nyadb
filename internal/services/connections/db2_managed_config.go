package connections

import (
	"encoding/hex"
	"net"
	"regexp"
	"strings"
)

// DB2ManagedConfig contains public JCC endpoint and driver selection data.
// The password belongs to the original session open request.
type DB2ManagedConfig struct {
	Host, Database, Username                   string
	Port                                       int
	DriverVersion, DriverSHA256                string
	ConnectTimeoutSeconds, QueryTimeoutSeconds int
}

var db2DatabaseName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]{0,7}$`)
var db2DriverVersion = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

func NormalizeDB2ManagedConfig(c DB2ManagedConfig) (DB2ManagedConfig, error) {
	return normalizeDB2Config(c, false)
}
func normalizeDB2Config(c DB2ManagedConfig, draft bool) (DB2ManagedConfig, error) {
	if c.Port == 0 {
		c.Port = 50000
	}
	if c.ConnectTimeoutSeconds == 0 {
		c.ConnectTimeoutSeconds = 30
	}
	if c.Port < 1 || c.Port > 65535 || c.ConnectTimeoutSeconds < 1 || c.ConnectTimeoutSeconds > 300 || c.QueryTimeoutSeconds < 0 || c.QueryTimeoutSeconds > 3600 {
		return c, ErrInvalid
	}
	// The agent constructs jdbc:db2://host:port/database. No user-supplied
	// properties, alternate URL or credentials may enter that address.
	if c.Host == "" || !validEngineText(c.Host, 253) || strings.ContainsAny(c.Host, " ;=/\\@?#%[]") || strings.Contains(c.Host, ":") && net.ParseIP(c.Host) == nil || !db2DatabaseName.MatchString(c.Database) || strings.TrimSpace(c.Username) == "" || !validEngineText(c.Username, 128) {
		return c, ErrInvalid
	}
	c.Database = strings.ToUpper(c.Database)
	if draft && c.DriverVersion == "" && c.DriverSHA256 == "" {
		return c, nil
	}
	if !db2DriverVersion.MatchString(c.DriverVersion) || len(c.DriverSHA256) != 64 || strings.ToLower(c.DriverSHA256) != c.DriverSHA256 {
		return c, ErrInvalid
	}
	if _, err := hex.DecodeString(c.DriverSHA256); err != nil {
		return c, ErrInvalid
	}
	return c, nil
}
