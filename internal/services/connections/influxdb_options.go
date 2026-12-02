package connections

import (
	"net"
	"strconv"
	"strings"
)

// InfluxDBOptions keeps the storage schema, native server version and query
// language independent. Database in Profile is a bucket for Flux or a database
// (an explicit DBRP mapping on V2) for InfluxQL. APIPath is only a proxy prefix.
// Passwords and tokens never belong to these settings.
type InfluxDBOptions struct {
	Version               int    `json:"version"`
	ServerVersion         int    `json:"server_version"`
	Language              string `json:"language"`
	Auth                  string `json:"auth"`
	Organization          string `json:"organization,omitempty"`
	CAFile                string `json:"ca_file,omitempty"`
	ServerName            string `json:"server_name,omitempty"`
	APIPath               string `json:"api_path,omitempty"`
	URLParams             string `json:"url_params,omitempty"`
	ConnectTimeoutSeconds int    `json:"connect_timeout_seconds"`
	RequestTimeoutSeconds int    `json:"request_timeout_seconds"`
}

func DefaultInfluxDBOptions() InfluxDBOptions {
	return InfluxDBOptions{Version: 1, ServerVersion: 1, Language: "influxql", Auth: "none", ConnectTimeoutSeconds: 10, RequestTimeoutSeconds: 40}
}

func NormalizeInfluxDBOptions(o InfluxDBOptions) (InfluxDBOptions, error) {
	// Only an entirely absent in-memory configuration receives legacy V1
	// defaults. A partially populated or damaged persisted mode must not change
	// language or authentication through implicit defaults.
	if o == (InfluxDBOptions{}) {
		o = DefaultInfluxDBOptions()
	}
	if o.Version != 1 || o.ServerVersion != 1 && o.ServerVersion != 2 ||
		o.Language != "influxql" && o.Language != "flux" || o.ServerVersion == 1 && o.Language != "influxql" ||
		o.Auth != "none" && o.Auth != "basic" && o.Auth != "token" || o.ConnectTimeoutSeconds < 1 || o.RequestTimeoutSeconds < 1 {
		return o, ErrInvalid
	}
	username := ""
	if o.Auth == "basic" {
		username = "validation"
	}
	c, err := NormalizeInfluxDBConfig(InfluxDBConfig{Version: o.ServerVersion, Username: username, Organization: o.Organization,
		Endpoint: "https://localhost:8086", Auth: o.Auth, TLSMode: "verify-full", CAFile: o.CAFile, ServerName: o.ServerName,
		APIPath: o.APIPath, URLParams: o.URLParams, ConnectTimeoutSeconds: o.ConnectTimeoutSeconds, RequestTimeoutSeconds: o.RequestTimeoutSeconds})
	if err != nil {
		return o, err
	}
	o.APIPath, o.URLParams, o.CAFile = c.APIPath, c.URLParams, c.CAFile
	return o, nil
}

func InfluxDBProfileConfig(p Profile) (InfluxDBConfig, error) {
	if p.Kind != InfluxDB || p.MySQLAdvanced != (MySQLAdvanced{}) || p.Host == "" || p.Port == 0 ||
		strings.ContainsAny(p.Host, "@/?!#\\, \t\r\n") || strings.Contains(p.Host, ":") && net.ParseIP(p.Host) == nil ||
		p.TLSMode != "disable" && p.TLSMode != "verify-full" && p.TLSMode != "require" {
		return InfluxDBConfig{}, ErrInvalid
	}
	o, err := NormalizeInfluxDBOptions(p.InfluxDBOptions)
	if err != nil {
		return InfluxDBConfig{}, err
	}
	scheme := "https"
	if p.TLSMode == "disable" {
		scheme = "http"
	}
	return NormalizeInfluxDBConfig(InfluxDBConfig{Version: o.ServerVersion, Username: p.Username, Organization: o.Organization,
		Endpoint: scheme + "://" + net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))), Database: p.Database, Auth: o.Auth,
		TLSMode: p.TLSMode, CAFile: o.CAFile, ServerName: o.ServerName, APIPath: o.APIPath, URLParams: o.URLParams,
		ConnectTimeoutSeconds: o.ConnectTimeoutSeconds, RequestTimeoutSeconds: o.RequestTimeoutSeconds})
}

func normalizeInfluxDBProfile(p Profile) (Profile, error) {
	o, err := NormalizeInfluxDBOptions(p.InfluxDBOptions)
	if err != nil {
		return p, err
	}
	p.InfluxDBOptions = o
	_, err = InfluxDBProfileConfig(p)
	return p, err
}
