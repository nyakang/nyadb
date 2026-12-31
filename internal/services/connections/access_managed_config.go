package connections

import (
	"encoding/hex"
	"path/filepath"
	"regexp"
	"strings"
)

// AccessManagedConfig describes an existing local Jet or ACE database.
// Passwords are supplied separately when opening the captured driver.
type AccessManagedConfig struct {
	Path, Username                             string
	DriverVersion, DriverSHA256                string
	ConnectTimeoutSeconds, QueryTimeoutSeconds int
}

var accessVersion = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

func NormalizeAccessManagedConfig(c AccessManagedConfig) (AccessManagedConfig, error) {
	return normalizeAccessConfig(c, false)
}
func normalizeAccessConfig(c AccessManagedConfig, draft bool) (AccessManagedConfig, error) {
	if c.ConnectTimeoutSeconds == 0 {
		c.ConnectTimeoutSeconds = 30
	}
	if c.ConnectTimeoutSeconds < 1 || c.ConnectTimeoutSeconds > 300 || c.QueryTimeoutSeconds < 0 || c.QueryTimeoutSeconds > 3600 || !validEngineText(c.Username, 128) {
		return c, ErrInvalid
	}
	// The original UCanAccess agent appends semicolon-delimited JDBC parameters.
	if !validEngineText(c.Path, 4096) || !filepath.IsAbs(c.Path) || filepath.Clean(c.Path) != c.Path || strings.Contains(c.Path, ";") || strings.HasPrefix(c.Path, `\\`) {
		return c, ErrInvalid
	}
	switch strings.ToLower(filepath.Ext(c.Path)) {
	case ".mdb", ".accdb":
	default:
		return c, ErrInvalid
	}
	if draft && c.DriverVersion == "" && c.DriverSHA256 == "" {
		return c, nil
	}
	if !accessVersion.MatchString(c.DriverVersion) || len(c.DriverSHA256) != 64 || strings.ToLower(c.DriverSHA256) != c.DriverSHA256 {
		return c, ErrInvalid
	}
	if _, err := hex.DecodeString(c.DriverSHA256); err != nil {
		return c, ErrInvalid
	}
	return c, nil
}
