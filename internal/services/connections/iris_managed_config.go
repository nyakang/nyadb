package connections

import "regexp"

// IRISManagedConfig binds one IRIS namespace to a pinned JDBC driver.
// The password belongs to the original session open request.
type IRISManagedConfig managedJDBCServer

var irisDatabaseName = regexp.MustCompile("^[%a-zA-Z][a-zA-Z0-9_-]{0,63}$")

func NormalizeIRISManagedConfig(c IRISManagedConfig) (IRISManagedConfig, error) {
	return normalizeIRISConfig(c, false)
}

func normalizeIRISConfig(c IRISManagedConfig, draft bool) (IRISManagedConfig, error) {
	v, err := normalizeJDBCServer(managedJDBCServer(c), 1972, irisDatabaseName, draft)
	return IRISManagedConfig(v), err
}
