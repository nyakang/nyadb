package connections

import (
	"encoding/hex"
	"path/filepath"
	"strings"
)

// FirebirdOptions contains only public server attachment and package settings.
// Database paths identify files on the server; passwords stay in the vault.
type FirebirdOptions struct {
	Version               int    `json:"version"`
	Role                  string `json:"role,omitempty"`
	Charset               string `json:"charset"`
	DataCharset           string `json:"data_charset,omitempty"`
	SQLDialect            int    `json:"sql_dialect"`
	DriverVersion         string `json:"driver_version,omitempty"`
	DriverSHA256          string `json:"driver_sha256,omitempty"`
	DriverDirectory       string `json:"driver_directory,omitempty"`
	ConnectTimeoutSeconds int    `json:"connect_timeout_seconds"`
	QueryTimeoutSeconds   int    `json:"query_timeout_seconds"`
	MaxConnections        int    `json:"max_connections"`
	MetadataReserve       int    `json:"metadata_reserve"`
	PoolWaitMillis        int    `json:"pool_wait_millis"`
}

func DefaultFirebirdOptions() FirebirdOptions {
	return FirebirdOptions{Version: 1, Charset: "UTF8", SQLDialect: 3, ConnectTimeoutSeconds: 30, MaxConnections: 4, MetadataReserve: 1, PoolWaitMillis: 5000}
}

func NormalizeFirebirdOptions(a FirebirdOptions) (FirebirdOptions, error) {
	if a == (FirebirdOptions{}) {
		a = DefaultFirebirdOptions()
	}
	if a.Version != 1 || !validEngineText(a.Role, 255) || !firebirdCharset.MatchString(a.Charset) {
		return a, ErrInvalid
	}
	a.Charset = strings.ToUpper(a.Charset)
	if a.DataCharset != "" {
		a.DataCharset = strings.ToUpper(a.DataCharset)
		if a.DataCharset != "GBK" && a.DataCharset != "GB18030" && a.DataCharset != "BIG5" {
			return a, ErrInvalid
		}
	}
	if a.SQLDialect != 1 && a.SQLDialect != 3 || a.ConnectTimeoutSeconds < 1 || a.ConnectTimeoutSeconds > 300 || a.QueryTimeoutSeconds < 0 || a.QueryTimeoutSeconds > 3600 || a.MaxConnections < 2 || a.MaxConnections > 16 || a.MetadataReserve < 1 || a.MetadataReserve >= a.MaxConnections || a.PoolWaitMillis < 250 || a.PoolWaitMillis > 300000 {
		return a, ErrInvalid
	}
	if a.DriverVersion != "" || a.DriverSHA256 != "" {
		if !firebirdPackageVersion.MatchString(a.DriverVersion) || len(a.DriverSHA256) != 64 || strings.ToLower(a.DriverSHA256) != a.DriverSHA256 {
			return a, ErrInvalid
		}
		if _, e := hex.DecodeString(a.DriverSHA256); e != nil {
			return a, ErrInvalid
		}
	}
	if a.DriverDirectory != "" && (!filepath.IsAbs(a.DriverDirectory) || !validEngineText(a.DriverDirectory, 4096)) {
		return a, ErrInvalid
	}
	return a, nil
}

func normalizeFirebirdProfile(p Profile) (Profile, error) {
	a, e := NormalizeFirebirdOptions(p.FirebirdOptions)
	p.FirebirdOptions = a
	if e != nil || p.MySQLAdvanced != (MySQLAdvanced{}) || p.TLSMode != "" {
		return p, ErrInvalid
	}
	// Validate the same exact server target as the managed adapter. An unselected
	// driver is valid for a saved draft but never for opening an attachment.
	c := firebirdProfileConfig(p)
	if e = validateFirebirdTarget(c); e != nil {
		return p, e
	}
	return p, nil
}

func firebirdProfileConfig(p Profile) FirebirdManagedConfig {
	a := p.FirebirdOptions
	return FirebirdManagedConfig{Host: p.Host, Port: int(p.Port), Database: p.Database, Username: p.Username, Role: a.Role, Charset: a.Charset, DataCharset: a.DataCharset, SQLDialect: a.SQLDialect, DriverVersion: a.DriverVersion, DriverSHA256: a.DriverSHA256, ConnectTimeoutSeconds: a.ConnectTimeoutSeconds, QueryTimeoutSeconds: a.QueryTimeoutSeconds, MaxConnections: a.MaxConnections, MetadataReserve: a.MetadataReserve, PoolWaitMillis: a.PoolWaitMillis}
}

func FirebirdProfileManagedConfig(p Profile) (FirebirdManagedConfig, error) {
	p, e := NormalizeProfile(p)
	if e != nil || p.Kind != Firebird {
		return FirebirdManagedConfig{}, ErrInvalid
	}
	return NormalizeFirebirdManagedConfig(firebirdProfileConfig(p))
}
