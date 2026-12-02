package connections

import (
	"net"
	"strconv"
	"strings"
)

// VictoriaMetricsOptions retains the native route and sample lookback. The
// metrics namespace is presentation only; credentials are supplied separately.
type VictoriaMetricsOptions struct {
	Version               int    `json:"version"`
	Auth                  string `json:"auth"`
	APIPath               string `json:"api_path"`
	Lookback              string `json:"lookback"`
	CAFile                string `json:"ca_file,omitempty"`
	ServerName            string `json:"server_name,omitempty"`
	ConnectTimeoutSeconds int    `json:"connect_timeout_seconds"`
	RequestTimeoutSeconds int    `json:"request_timeout_seconds"`
}

func DefaultVictoriaMetricsOptions() VictoriaMetricsOptions {
	return VictoriaMetricsOptions{Version: 1, Auth: "none", APIPath: "/prometheus", Lookback: "1h", ConnectTimeoutSeconds: 10, RequestTimeoutSeconds: 40}
}

func NormalizeVictoriaMetricsOptions(o VictoriaMetricsOptions) (VictoriaMetricsOptions, error) {
	if o == (VictoriaMetricsOptions{}) {
		o = DefaultVictoriaMetricsOptions()
	}
	if o.Version != 1 || o.Auth != "none" && o.Auth != "basic" || o.APIPath == "" || o.Lookback == "" || o.ConnectTimeoutSeconds < 1 || o.RequestTimeoutSeconds < 1 {
		return o, ErrInvalid
	}
	username := ""
	if o.Auth == "basic" {
		username = "validation"
	}
	c, err := NormalizeVictoriaMetricsConfig(VictoriaMetricsConfig{Endpoint: "https://localhost:8428", Auth: o.Auth, Username: username, APIPath: o.APIPath, Lookback: o.Lookback, TLSMode: "verify-full", CAFile: o.CAFile, ServerName: o.ServerName, ConnectTimeoutSeconds: o.ConnectTimeoutSeconds, RequestTimeoutSeconds: o.RequestTimeoutSeconds})
	if err != nil {
		return o, err
	}
	o.APIPath = c.APIPath
	return o, nil
}

func VictoriaMetricsProfileConfig(p Profile) (VictoriaMetricsConfig, error) {
	if p.Kind != VictoriaMetrics || p.MySQLAdvanced != (MySQLAdvanced{}) || p.Database != "" || p.Host == "" || p.Port == 0 || strings.ContainsAny(p.Host, "@/?!#\\, \t\r\n") || strings.Contains(p.Host, ":") && net.ParseIP(p.Host) == nil || p.TLSMode != "disable" && p.TLSMode != "verify-full" && p.TLSMode != "require" {
		return VictoriaMetricsConfig{}, ErrInvalid
	}
	o, err := NormalizeVictoriaMetricsOptions(p.VictoriaMetricsOptions)
	if err != nil {
		return VictoriaMetricsConfig{}, err
	}
	scheme := "https"
	if p.TLSMode == "disable" {
		scheme = "http"
	}
	return NormalizeVictoriaMetricsConfig(VictoriaMetricsConfig{Endpoint: scheme + "://" + net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))), Auth: o.Auth, Username: p.Username, APIPath: o.APIPath, Lookback: o.Lookback, TLSMode: p.TLSMode, CAFile: o.CAFile, ServerName: o.ServerName, ConnectTimeoutSeconds: o.ConnectTimeoutSeconds, RequestTimeoutSeconds: o.RequestTimeoutSeconds})
}

func normalizeVictoriaMetricsProfile(p Profile) (Profile, error) {
	o, err := NormalizeVictoriaMetricsOptions(p.VictoriaMetricsOptions)
	if err != nil {
		return p, err
	}
	p.VictoriaMetricsOptions = o
	_, err = VictoriaMetricsProfileConfig(p)
	return p, err
}
