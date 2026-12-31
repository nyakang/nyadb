package connections

import "regexp"

// DB2ManagedConfig contains public JCC endpoint and driver selection data.
// The password belongs to the original session open request.
type DB2ManagedConfig managedJDBCServer

var db2DatabaseName = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_]{0,7}$")

func NormalizeDB2ManagedConfig(c DB2ManagedConfig) (DB2ManagedConfig, error) {
	return normalizeDB2Config(c, false)
}

func normalizeDB2Config(c DB2ManagedConfig, draft bool) (DB2ManagedConfig, error) {
	v, err := normalizeJDBCServer(managedJDBCServer(c), 50000, db2DatabaseName, draft)
	return DB2ManagedConfig(v), err
}
