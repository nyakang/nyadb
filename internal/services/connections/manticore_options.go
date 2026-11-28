package connections

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// ManticoreOptions configures native sessions without ordinary MySQL defaults.
// Authentication secrets are supplied independently of saved profiles.
type ManticoreOptions struct {
	Version               int `json:"version"`
	ConnectTimeoutSeconds int `json:"connect_timeout_seconds"`
	QueryTimeoutSeconds   int `json:"query_timeout_seconds"`
	MaxConnections        int `json:"max_connections"`
	SQLMaxConnections     int `json:"sql_max_connections"`
}

func DefaultManticoreOptions() ManticoreOptions {
	return ManticoreOptions{Version: 1, ConnectTimeoutSeconds: 10, QueryTimeoutSeconds: 60, MaxConnections: 4, SQLMaxConnections: 4}
}
func NormalizeManticoreOptions(o ManticoreOptions) (ManticoreOptions, error) {
	if o.Version == 0 {
		d := DefaultManticoreOptions()
		if o.ConnectTimeoutSeconds == 0 {
			o.ConnectTimeoutSeconds = d.ConnectTimeoutSeconds
		}
		if o.QueryTimeoutSeconds == 0 {
			o.QueryTimeoutSeconds = d.QueryTimeoutSeconds
		}
		if o.MaxConnections == 0 {
			o.MaxConnections = d.MaxConnections
		}
		if o.SQLMaxConnections == 0 {
			o.SQLMaxConnections = d.SQLMaxConnections
		}
		o.Version = 1
	}
	if o.Version != 1 || o.ConnectTimeoutSeconds < 1 || o.ConnectTimeoutSeconds > 300 || o.QueryTimeoutSeconds < 1 || o.QueryTimeoutSeconds > 3600 || o.MaxConnections < 1 || o.MaxConnections > 64 || o.SQLMaxConnections < 1 || o.SQLMaxConnections > 32 {
		return o, fmt.Errorf("%w: invalid Manticore options", ErrInvalid)
	}
	return o, nil
}
func normalizeManticoreProfile(p Profile) (Profile, error) {
	var err error
	p.ManticoreOptions, err = NormalizeManticoreOptions(p.ManticoreOptions)
	if err != nil {
		return p, err
	}
	if p.Database == "" {
		p.Database = "Manticore"
	}
	if p.TLSMode == "" {
		p.TLSMode = "disable"
	}
	if p.Database != "Manticore" || p.Port == 0 || p.MySQLAdvanced != (MySQLAdvanced{}) || p.TLSMode != "disable" {
		return p, fmt.Errorf("%w: unsupported Manticore connection settings", ErrInvalid)
	}
	_, err = NormalizeManticoreConfig(manticoreProfileConfig(p))
	return p, err
}
func manticoreProfileConfig(p Profile) ManticoreConfig {
	o := p.ManticoreOptions
	return ManticoreConfig{Host: p.Host, Port: p.Port, Username: p.Username, ConnectTimeoutSeconds: o.ConnectTimeoutSeconds, QueryTimeoutSeconds: o.QueryTimeoutSeconds, MaxConnections: o.MaxConnections, SQLMaxConnections: o.SQLMaxConnections}
}
func ManticoreProfileConfig(p Profile) (ManticoreConfig, error) {
	if p.Kind != ManticoreSearch {
		return ManticoreConfig{}, ErrInvalid
	}
	checked, err := NormalizeProfile(p)
	if err != nil {
		return ManticoreConfig{}, err
	}
	return manticoreProfileConfig(checked), nil
}
func parseManticoreURI(u *url.URL) (URIImport, error) {
	fail := func() (URIImport, error) { return URIImport{}, ErrURIOptions }
	p, _ := Defaults(ManticoreSearch)
	p.Host = u.Hostname()
	if strings.HasSuffix(u.Host, ":") || strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") {
		return fail()
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return fail()
		}
		p.Port = uint16(n)
	}
	secret := ""
	if u.User != nil {
		p.Username = u.User.Username()
		secret, _ = u.User.Password()
	}
	if u.Path != "" && u.Path != "/" && u.Path != "/Manticore" {
		return fail()
	}
	values, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return fail()
	}
	for key, vs := range values {
		if len(vs) != 1 || vs[0] == "" {
			return fail()
		}
		n, err := strconv.Atoi(vs[0])
		if err != nil {
			return fail()
		}
		switch key {
		case "connect_timeout":
			p.ManticoreOptions.ConnectTimeoutSeconds = n
		case "query_timeout":
			p.ManticoreOptions.QueryTimeoutSeconds = n
		case "max_connections":
			p.ManticoreOptions.MaxConnections = n
		case "sql_max_connections":
			p.ManticoreOptions.SQLMaxConnections = n
		default:
			return fail()
		}
	}
	p.Name = "Manticore Search · " + p.Host
	p, err = NormalizeProfile(p)
	if err != nil {
		return fail()
	}
	return URIImport{Profile: p, Password: secret}, nil
}
