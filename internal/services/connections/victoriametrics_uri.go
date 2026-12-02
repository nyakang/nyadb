package connections

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ParseVictoriaMetricsURI requires the caller to have selected VictoriaMetrics
// when accepting an HTTP URL. It never infers a database product from HTTP.
func ParseVictoriaMetricsURI(raw string) (URIImport, error) {
	fail := func() (URIImport, error) { return URIImport{}, ErrURIOptions }
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 16<<10 || !utf8.ValidString(raw) || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return fail()
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.Fragment != "" || strings.ContainsRune(raw, '#') || u.RawPath != "" || u.ForceQuery || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") {
		return fail()
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" && scheme != "victoriametrics" && scheme != "victoriametricss" {
		return fail()
	}
	p, _ := Defaults(VictoriaMetrics)
	p.Host = u.Hostname()
	if scheme == "https" || scheme == "victoriametricss" {
		p.TLSMode = "verify-full"
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return fail()
		}
		p.Port = uint16(n)
	}
	if u.Path != "" {
		p.VictoriaMetricsOptions.APIPath = u.Path
	}
	secret, supplied := "", false
	if u.User != nil {
		p.Username = u.User.Username()
		if p.Username == "" {
			return fail()
		}
		p.VictoriaMetricsOptions.Auth = "basic"
		secret, supplied = u.User.Password()
	}
	options, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return fail()
	}
	for key, values := range options {
		if len(values) != 1 || values[0] == "" {
			return fail()
		}
		value := values[0]
		switch key {
		case "auth":
			p.VictoriaMetricsOptions.Auth = value
		case "lookback":
			p.VictoriaMetricsOptions.Lookback = value
		case "sslmode":
			p.TLSMode = value
		case "ca_file":
			p.VictoriaMetricsOptions.CAFile = value
		case "server_name":
			p.VictoriaMetricsOptions.ServerName = value
		case "connect_timeout", "request_timeout":
			n, err := strconv.Atoi(value)
			if err != nil || n <= 0 || strconv.Itoa(n) != value {
				return fail()
			}
			if key == "connect_timeout" {
				p.VictoriaMetricsOptions.ConnectTimeoutSeconds = n
			} else {
				p.VictoriaMetricsOptions.RequestTimeoutSeconds = n
			}
		default:
			return fail()
		}
	}
	if scheme == "http" && p.TLSMode != "disable" || (scheme == "https" || scheme == "victoriametricss") && p.TLSMode == "disable" {
		return fail()
	}
	p.Name = "VictoriaMetrics · " + p.Host
	if len([]rune(p.Name)) > 120 {
		p.Name = string([]rune(p.Name)[:120])
	}
	p, err = NormalizeProfile(p)
	if err != nil {
		return fail()
	}
	cfg, err := VictoriaMetricsProfileConfig(p)
	if err != nil || supplied && ValidateVictoriaMetricsCredential(cfg, secret) != nil {
		return fail()
	}
	return URIImport{Profile: p, Password: secret}, nil
}
