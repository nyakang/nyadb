package connections

import "path/filepath"

type IRISOptions packageConnectionOptions

func irisConfig(p Profile) IRISManagedConfig {
	a := p.IRISOptions
	return IRISManagedConfig{Host: p.Host, Port: int(p.Port), Database: p.Database, Username: p.Username, DriverVersion: a.DriverVersion, DriverSHA256: a.DriverSHA256, ConnectTimeoutSeconds: a.ConnectTimeoutSeconds, QueryTimeoutSeconds: a.QueryTimeoutSeconds}
}

func normalizeIRISProfile(p Profile) (Profile, error) {
	a := p.IRISOptions
	if p.Port == 0 || p.TLSMode != "" || p.MySQLAdvanced != (MySQLAdvanced{}) || a.Version != 1 || a.ConnectTimeoutSeconds < 1 || a.DriverDirectory != "" && (!filepath.IsAbs(a.DriverDirectory) || !validEngineText(a.DriverDirectory, 4096)) {
		return p, ErrInvalid
	}
	c, err := normalizeIRISConfig(irisConfig(p), true)
	p.Database = c.Database
	return p, err
}

func IRISProfileManagedConfig(p Profile) (IRISManagedConfig, error) {
	p, err := NormalizeProfile(p)
	if err != nil || p.Kind != IRIS {
		return IRISManagedConfig{}, ErrInvalid
	}
	return NormalizeIRISManagedConfig(irisConfig(p))
}
