package connections

import (
	"path/filepath"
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
	TLSMode, CertificateFile                   string
}

// ValidDB2CertificateFile rejects JCC property separators as well as relative paths.
func ValidDB2CertificateFile(path string) bool {
	return path == "" || filepath.IsAbs(path) && strings.TrimSpace(path) == path && validEngineText(path, 4096) && !strings.ContainsAny(path, ";{}")
}

var db2DatabaseName = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_]{0,7}$")

func NormalizeDB2ManagedConfig(c DB2ManagedConfig) (DB2ManagedConfig, error) {
	return normalizeDB2Config(c, false)
}

func normalizeDB2Config(c DB2ManagedConfig, draft bool) (DB2ManagedConfig, error) {
	if c.TLSMode == "" {
		c.TLSMode = "disable"
	}
	switch c.TLSMode {
	case "disable":
		if c.CertificateFile != "" {
			return c, ErrInvalid
		}
	case "verify-ca", "verify-full":
		if !ValidDB2CertificateFile(c.CertificateFile) {
			return c, ErrInvalid
		}
	default:
		return c, ErrInvalid
	}
	v, err := normalizeJDBCServer(managedJDBCServer{
		Host: c.Host, Port: c.Port, Database: c.Database, Username: c.Username,
		DriverVersion: c.DriverVersion, DriverSHA256: c.DriverSHA256,
		ConnectTimeoutSeconds: c.ConnectTimeoutSeconds, QueryTimeoutSeconds: c.QueryTimeoutSeconds,
	}, 50000, db2DatabaseName, draft)
	c.Port, c.Database, c.ConnectTimeoutSeconds = v.Port, v.Database, v.ConnectTimeoutSeconds
	return c, err
}
