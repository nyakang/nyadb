package connections

import (
	"path/filepath"
	"regexp"
	"strings"
)

type KylinOptions packageConnectionOptions

var kylinProject = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_-]{0,49}$`)

func normalizeKylinProfile(p Profile) (Profile, error) {
	a := p.KylinOptions
	if strings.Contains(p.Username, ":") || strings.Contains(p.Host, ",") || p.Port == 0 || p.TLSMode != "" || p.MySQLAdvanced != (MySQLAdvanced{}) || a.Version != 1 || a.ConnectTimeoutSeconds < 1 || a.DriverDirectory != "" && (!filepath.IsAbs(a.DriverDirectory) || !validEngineText(a.DriverDirectory, 4096)) {
		return p, ErrInvalid
	}
	// The path is a project. Preserve its spelling, including case.
	_, err := normalizeJDBCServer(managedJDBCServer{Host: p.Host, Port: int(p.Port), Database: p.Database, Username: p.Username, DriverVersion: a.DriverVersion, DriverSHA256: a.DriverSHA256, ConnectTimeoutSeconds: a.ConnectTimeoutSeconds, QueryTimeoutSeconds: a.QueryTimeoutSeconds}, 7070, kylinProject, true)
	return p, err
}
