package connections

import (
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DynamoDBOptions stores public transport policy. AWS credentials and the
// optional session token are always supplied through the credential vault.
type DynamoDBOptions struct {
	Version               int    `json:"version"`
	CAFile                string `json:"ca_file,omitempty"`
	ServerName            string `json:"server_name,omitempty"`
	ConnectTimeoutSeconds int    `json:"connect_timeout_seconds"`
	RequestTimeoutSeconds int    `json:"request_timeout_seconds"`
}

func DefaultDynamoDBOptions() DynamoDBOptions {
	return DynamoDBOptions{Version: 1, ConnectTimeoutSeconds: 10, RequestTimeoutSeconds: 40}
}

func NormalizeDynamoDBOptions(o DynamoDBOptions) (DynamoDBOptions, error) {
	if o == (DynamoDBOptions{}) {
		o = DefaultDynamoDBOptions()
	}
	if o.Version != 1 || o.ConnectTimeoutSeconds < 1 || o.ConnectTimeoutSeconds > 120 || o.RequestTimeoutSeconds < 1 || o.RequestTimeoutSeconds > 600 {
		return o, fmt.Errorf("%w: invalid DynamoDB options", ErrInvalid)
	}
	if !validEngineText(o.CAFile, 4096) || o.CAFile != "" && !filepath.IsAbs(o.CAFile) {
		return o, fmt.Errorf("%w: invalid DynamoDB CA file", ErrInvalid)
	}
	if !validEngineText(o.ServerName, 253) || strings.ContainsAny(o.ServerName, "/@?#\\: \t\r\n") {
		return o, fmt.Errorf("%w: invalid DynamoDB server name", ErrInvalid)
	}
	return o, nil
}

var dynamoRegionHost = regexp.MustCompile(`(?i)^dynamodb(?:-fips)?\.([a-z0-9-]+)\.(?:amazonaws\.com(?:\.cn)?|api\.aws)$`)

func dynamoRegionFromHost(host string) string {
	m := dynamoRegionHost.FindStringSubmatch(host)
	if len(m) == 2 {
		return strings.ToLower(m[1])
	}
	return ""
}

func dynamoHostValid(host string) bool {
	return host != "" && validEngineText(host, 255) && !strings.ContainsAny(host, "@/?#\\, \t\r\n") && (strings.Count(host, ":") == 0 || net.ParseIP(host) != nil)
}

func dynamoProfileEndpoint(p Profile) string {
	scheme := "https"
	if p.TLSMode == "disable" {
		scheme = "http"
	}
	return scheme + "://" + net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port)))
}

// DynamoDBProfileConfig converts a public profile to the native transport
// configuration. An empty AccessKeyID is permitted while editing a profile.
// The native session still rejects it before opening a connection.
func DynamoDBProfileConfig(p Profile) (DynamoDBConfig, error) {
	checked, err := NormalizeProfile(p)
	if err != nil {
		return DynamoDBConfig{}, err
	}
	o := checked.DynamoDBOptions
	cfg := DynamoDBConfig{
		Endpoint: dynamoProfileEndpoint(checked), Region: checked.Database, AccessKeyID: checked.Username,
		TLSMode: checked.TLSMode, CAFile: o.CAFile, ServerName: o.ServerName,
		ConnectTimeoutSeconds: o.ConnectTimeoutSeconds, RequestTimeoutSeconds: o.RequestTimeoutSeconds,
	}
	access := cfg.AccessKeyID
	if access == "" {
		access = "AKIDEDITING"
	}
	validated, err := NormalizeDynamoDBConfig(DynamoDBConfig{Endpoint: cfg.Endpoint, Region: cfg.Region, AccessKeyID: access, TLSMode: cfg.TLSMode, CAFile: cfg.CAFile, ServerName: cfg.ServerName, ConnectTimeoutSeconds: cfg.ConnectTimeoutSeconds, RequestTimeoutSeconds: cfg.RequestTimeoutSeconds})
	if err != nil {
		return DynamoDBConfig{}, err
	}
	validated.AccessKeyID = cfg.AccessKeyID
	return validated, nil
}

func normalizeDynamoDBProfile(p Profile) (Profile, error) {
	var err error
	p.DynamoDBOptions, err = NormalizeDynamoDBOptions(p.DynamoDBOptions)
	if err != nil {
		return p, err
	}
	if p.MySQLAdvanced != (MySQLAdvanced{}) || !dynamoHostValid(p.Host) || p.Port == 0 || p.Database == "" || !validEngineText(p.Database, 64) || strings.ContainsAny(p.Database, "/?#\\ \t\r\n") || !validEngineText(p.Username, 256) || strings.ContainsAny(p.Username, "\r\n") {
		return p, fmt.Errorf("%w: invalid DynamoDB endpoint or credentials identity", ErrInvalid)
	}
	if p.TLSMode == "" {
		p.TLSMode = "verify-full"
	}
	if p.TLSMode != "disable" && p.TLSMode != "verify-full" {
		return p, fmt.Errorf("%w: DynamoDB TLS must be disable or verify-full", ErrInvalid)
	}
	if p.TLSMode == "disable" && (p.DynamoDBOptions.CAFile != "" || p.DynamoDBOptions.ServerName != "") {
		return p, fmt.Errorf("%w: DynamoDB certificate settings require TLS", ErrInvalid)
	}
	// Validate endpoint, region, and optional identity with a harmless marker
	// because NormalizeDynamoDBConfig intentionally requires an access key for
	// a live client while profile editing permits the field to be blank.
	access := p.Username
	if access == "" {
		access = "AKIDEDITING"
	}
	cfg := DynamoDBConfig{Endpoint: dynamoProfileEndpoint(p), Region: p.Database, AccessKeyID: access, TLSMode: p.TLSMode, CAFile: p.DynamoDBOptions.CAFile, ServerName: p.DynamoDBOptions.ServerName, ConnectTimeoutSeconds: p.DynamoDBOptions.ConnectTimeoutSeconds, RequestTimeoutSeconds: p.DynamoDBOptions.RequestTimeoutSeconds}
	if _, err = NormalizeDynamoDBConfig(cfg); err != nil {
		return p, err
	}
	return p, nil
}

// ParseDynamoDBURI accepts the explicit dynamodb:// form. When current is a
// DynamoDB profile it also accepts an HTTP(S) endpoint, preserving a custom
// region and existing access key only when the endpoint itself is unchanged.
func ParseDynamoDBURI(raw string, current Profile) (URIImport, error) {
	fail := func() (URIImport, error) { return URIImport{}, ErrURIOptions }
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 16<<10 || !utf8.ValidString(raw) || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return fail()
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.Fragment != "" || strings.ContainsRune(raw, '#') || u.RawPath != "" || u.Path != "" && u.Path != "/" || u.ForceQuery || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") {
		return fail()
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "dynamodb" && scheme != "dynamodbs" && scheme != "http" && scheme != "https" {
		return fail()
	}
	if (scheme == "http" || scheme == "https") && current.Kind != DynamoDB {
		return fail()
	}
	p, err := Defaults(DynamoDB)
	if err != nil {
		return fail()
	}
	if current.Kind == DynamoDB && (scheme == "http" || scheme == "https") {
		p.DynamoDBOptions = current.DynamoDBOptions
	}
	p.Host = u.Hostname()
	p.Port = 0
	if value := u.Port(); value != "" {
		n, e := strconv.ParseUint(value, 10, 16)
		if e != nil || n == 0 {
			return fail()
		}
		p.Port = uint16(n)
	} else if scheme == "http" {
		p.Port = 80
	} else {
		p.Port = 443
	}
	if scheme == "http" {
		p.TLSMode = "disable"
	} else {
		p.TLSMode = "verify-full"
	}
	if scheme == "http" {
		p.DynamoDBOptions.CAFile, p.DynamoDBOptions.ServerName = "", ""
	}
	if scheme == "dynamodb" {
		p.TLSMode = "verify-full"
	} else if scheme == "dynamodbs" {
		p.TLSMode = "verify-full"
	}
	if current.Kind == DynamoDB && (scheme == "http" || scheme == "https") && current.Host == p.Host && current.Port == p.Port && current.TLSMode == p.TLSMode {
		p.Username = current.Username
	}
	if inferred := dynamoRegionFromHost(p.Host); inferred != "" {
		p.Database = inferred
	} else if current.Kind == DynamoDB && current.Database != "" {
		p.Database = current.Database
	}
	password := ""
	if u.User != nil {
		p.Username = u.User.Username()
		if p.Username == "" {
			return fail()
		}
		if supplied, ok := u.User.Password(); ok {
			if supplied == "" {
				return fail()
			}
			password = supplied
		}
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
		case "region":
			p.Database = value
		case "sslmode":
			p.TLSMode = strings.ToLower(value)
		case "ca_file":
			p.DynamoDBOptions.CAFile = value
		case "server_name":
			p.DynamoDBOptions.ServerName = value
		case "connect_timeout", "request_timeout":
			n, e := strconv.Atoi(value)
			if e != nil || n <= 0 || strconv.Itoa(n) != value {
				return fail()
			}
			if key == "connect_timeout" {
				p.DynamoDBOptions.ConnectTimeoutSeconds = n
			} else {
				p.DynamoDBOptions.RequestTimeoutSeconds = n
			}
		default:
			return fail()
		}
	}
	if scheme == "http" && p.TLSMode != "disable" || (scheme == "https" || scheme == "dynamodbs") && p.TLSMode == "disable" {
		return fail()
	}
	if password != "" {
		if ValidateDynamoDBSecrets(password, "temporary") != nil {
			return fail()
		}
	} else if u.User != nil && p.Username == "" {
		return fail()
	}
	p.Name = "DynamoDB · " + p.Host
	if len([]rune(p.Name)) > 120 {
		p.Name = string([]rune(p.Name)[:120])
	}
	p, err = NormalizeProfile(p)
	if err != nil {
		return fail()
	}
	return URIImport{Profile: p, Password: password}, nil
}
