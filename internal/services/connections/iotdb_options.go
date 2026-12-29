package connections

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// IoTDBOptions describe the native Apache IoTDB RPC session and its query leases.
type IoTDBOptions struct {
	Version               int      `json:"version"`
	Dialect               string   `json:"dialect,omitempty"`
	ConnectTimeoutSeconds int      `json:"connect_timeout_seconds"`
	QueryTimeoutSeconds   int      `json:"query_timeout_seconds"`
	FetchSize             int      `json:"fetch_size"`
	MaxConnections        int      `json:"max_connections"`
	SQLMaxConnections     int      `json:"sql_max_connections"`
	TimeZone              string   `json:"time_zone,omitempty"`
	ConnectRetryMax       int      `json:"connect_retry_max"`
	NodeURLs              []string `json:"node_urls,omitempty"`
	EnableCompression     bool     `json:"enable_compression,omitempty"`
	ReadOnly              bool     `json:"read_only,omitempty"`
	CAFile                string   `json:"ca_file,omitempty"`
	ClientCertFile        string   `json:"client_cert_file,omitempty"`
	ClientKeyFile         string   `json:"client_key_file,omitempty"`
	ServerName            string   `json:"server_name,omitempty"`
	InsecureSkipVerify    bool     `json:"insecure_skip_verify,omitempty"`
}

func DefaultIoTDBOptions() IoTDBOptions {
	return IoTDBOptions{Version: 1, Dialect: "tree", ConnectTimeoutSeconds: 10, QueryTimeoutSeconds: 60, FetchSize: 1024, MaxConnections: 4, SQLMaxConnections: 4, TimeZone: "Asia/Shanghai", ConnectRetryMax: 3}
}

func NormalizeIoTDBOptions(o IoTDBOptions) (IoTDBOptions, error) {
	if o.Version == 0 {
		d := DefaultIoTDBOptions()
		if o.Dialect == "" {
			o.Dialect = d.Dialect
		}
		if o.ConnectTimeoutSeconds == 0 {
			o.ConnectTimeoutSeconds = d.ConnectTimeoutSeconds
		}
		if o.QueryTimeoutSeconds == 0 {
			o.QueryTimeoutSeconds = d.QueryTimeoutSeconds
		}
		if o.FetchSize == 0 {
			o.FetchSize = d.FetchSize
		}
		if o.MaxConnections == 0 {
			o.MaxConnections = d.MaxConnections
		}
		if o.SQLMaxConnections == 0 {
			o.SQLMaxConnections = d.SQLMaxConnections
		}
		if o.TimeZone == "" {
			o.TimeZone = d.TimeZone
		}
		if o.ConnectRetryMax == 0 {
			o.ConnectRetryMax = d.ConnectRetryMax
		}
		o.Version = 1
	}
	if o.Dialect == "" {
		o.Dialect = "tree"
	}
	if o.TimeZone == "" {
		o.TimeZone = DefaultIoTDBOptions().TimeZone
	}
	if o.ConnectRetryMax == 0 {
		o.ConnectRetryMax = DefaultIoTDBOptions().ConnectRetryMax
	}
	var nodes []string
	for _, raw := range o.NodeURLs {
		node := strings.TrimSpace(raw)
		if node == "" {
			return o, fmt.Errorf("%w: invalid IoTDB node URL", ErrInvalid)
		}
		host, port, err := net.SplitHostPort(node)
		if err != nil || host == "" {
			return o, fmt.Errorf("%w: invalid IoTDB node URL", ErrInvalid)
		}
		portNumber, err := strconv.ParseUint(port, 10, 16)
		if err != nil || portNumber == 0 || strings.ContainsAny(host, "@/?#!\\ \t\r\n") {
			return o, fmt.Errorf("%w: invalid IoTDB node URL", ErrInvalid)
		}
		nodes = append(nodes, net.JoinHostPort(host, strconv.FormatUint(portNumber, 10)))
	}
	o.NodeURLs = nodes
	if _, err := time.LoadLocation(o.TimeZone); err != nil {
		return o, fmt.Errorf("%w: invalid IoTDB time zone", ErrInvalid)
	}
	if (o.Dialect != "tree" && o.Dialect != "table") || o.Version != 1 || o.ConnectTimeoutSeconds < 1 || o.ConnectTimeoutSeconds > 300 || o.QueryTimeoutSeconds < 1 || o.QueryTimeoutSeconds > 3600 || o.FetchSize < 1 || o.FetchSize > 100000 || o.MaxConnections < 1 || o.MaxConnections > 64 || o.SQLMaxConnections < 1 || o.SQLMaxConnections > 32 || o.ConnectRetryMax < 1 || o.ConnectRetryMax > 64 || len(o.CAFile) > 4096 || len(o.ClientCertFile) > 4096 || len(o.ClientKeyFile) > 4096 || len(o.ServerName) > 253 || strings.ContainsAny(o.ServerName, "@/?#!\\ \t\r\n") {
		return o, fmt.Errorf("%w: invalid IoTDB options", ErrInvalid)
	}
	return o, nil
}

func normalizeIoTDBProfile(p Profile) (Profile, error) {
	var err error
	p.IoTDBOptions, err = NormalizeIoTDBOptions(p.IoTDBOptions)
	if err != nil {
		return p, err
	}
	p.Database = strings.TrimSpace(p.Database)
	if p.TLSMode == "" {
		p.TLSMode = "disable"
	}
	if (p.Database != "" && (len(p.Database) > 1024 || !utf8.ValidString(p.Database) || strings.IndexFunc(p.Database, unicode.IsControl) >= 0 || strings.ContainsAny(p.Database, "`/\\"))) || p.Host == "" || len(p.Host) > 253 || p.Port == 0 || strings.ContainsAny(p.Host, "@/?#!\\ \t\r\n") || strings.Contains(p.Host, ":") && net.ParseIP(p.Host) == nil || p.Username == "" || len(p.Username) > 256 || !utf8.ValidString(p.Username) || strings.IndexFunc(p.Username, unicode.IsControl) >= 0 || p.MySQLAdvanced != (MySQLAdvanced{}) || (p.TLSMode != "disable" && p.TLSMode != "require" && p.TLSMode != "verify-full") || p.TLSMode == "disable" && (p.IoTDBOptions.CAFile != "" || p.IoTDBOptions.ClientCertFile != "" || p.IoTDBOptions.ClientKeyFile != "" || p.IoTDBOptions.ServerName != "" || p.IoTDBOptions.InsecureSkipVerify) || p.TLSMode == "verify-full" && p.IoTDBOptions.InsecureSkipVerify || (p.IoTDBOptions.ClientCertFile == "") != (p.IoTDBOptions.ClientKeyFile == "") {
		return p, fmt.Errorf("%w: invalid IoTDB profile", ErrInvalid)
	}
	return p, nil
}

func parseIoTDBURI(u *url.URL) (URIImport, error) {
	fail := func() (URIImport, error) { return URIImport{}, ErrURIOptions }
	p, _ := Defaults(IoTDB)
	p.Host = u.Hostname()
	if strings.HasSuffix(u.Host, ":") || strings.Count(u.Host, ":") > 1 && !strings.HasPrefix(u.Host, "[") {
		return fail()
	}
	if port := u.Port(); port != "" {
		n, e := strconv.ParseUint(port, 10, 16)
		if e != nil || n == 0 {
			return fail()
		}
		p.Port = uint16(n)
	}
	password := ""
	if u.User != nil {
		p.Username = u.User.Username()
		password, _ = u.User.Password()
	}
	if strings.Count(strings.TrimPrefix(u.Path, "/"), "/") != 0 {
		return fail()
	}
	p.Database = strings.TrimPrefix(u.Path, "/")
	options, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return fail()
	}
	for key, values := range options {
		if len(values) != 1 || values[0] == "" {
			return fail()
		}
		v := values[0]
		switch key {
		case "database", "db":
			if len(v) > 1024 || strings.ContainsAny(v, "`/\\") {
				return fail()
			}
			p.Database = v
		case "read_only":
			if v != "true" && v != "false" {
				return fail()
			}
			p.IoTDBOptions.ReadOnly = v == "true"
		case "sql_dialect":
			if v != "tree" && v != "table" {
				return fail()
			}
			p.IoTDBOptions.Dialect = v
		case "connect_timeout", "connect_timeout_ms", "query_timeout", "fetch_size", "max_connections", "sql_max_connections", "connect_retry_max":
			n, e := strconv.Atoi(v)
			if e != nil {
				return fail()
			}
			switch key {
			case "connect_timeout", "connect_timeout_ms":
				if key == "connect_timeout_ms" {
					if n < 1000 || n%1000 != 0 {
						return fail()
					}
					n /= 1000
				}
				p.IoTDBOptions.ConnectTimeoutSeconds = n
			case "query_timeout":
				p.IoTDBOptions.QueryTimeoutSeconds = n
			case "fetch_size":
				p.IoTDBOptions.FetchSize = n
			case "max_connections":
				p.IoTDBOptions.MaxConnections = n
			case "sql_max_connections":
				p.IoTDBOptions.SQLMaxConnections = n
			case "connect_retry_max":
				p.IoTDBOptions.ConnectRetryMax = n
			}
		case "time_zone", "timezone", "zone_id":
			p.IoTDBOptions.TimeZone = v
		case "enable_compression", "rpc_compression", "rpc_compress":
			if v != "true" && v != "false" {
				return fail()
			}
			// The documented spelling wins over compatibility aliases.
			if key == "enable_compression" || (key == "rpc_compression" && !hasQueryKey(options, "enable_compression")) || (key == "rpc_compress" && !hasQueryKey(options, "enable_compression") && !hasQueryKey(options, "rpc_compression")) {
				p.IoTDBOptions.EnableCompression = v == "true"
			}
		case "node_urls", "nodes":
			parts := strings.Split(v, ",")
			if len(parts) == 0 {
				return fail()
			}
			p.IoTDBOptions.NodeURLs = parts
		case "ssl", "useSSL", "use_ssl", "tls":
			if v != "true" && v != "false" {
				return fail()
			}
			if v == "true" {
				p.TLSMode = "require"
			} else {
				p.TLSMode = "disable"
			}
		case "tls_mode", "sslmode":
			if v != "disable" && v != "require" && v != "verify-full" {
				return fail()
			}
			p.TLSMode = v
		case "insecure_skip_verify":
			if v != "true" && v != "false" {
				return fail()
			}
			p.IoTDBOptions.InsecureSkipVerify = v == "true"
		case "ca_file", "ca_cert_path":
			p.IoTDBOptions.CAFile = v
		case "client_cert_file", "client_cert_path", "cert_file":
			p.IoTDBOptions.ClientCertFile = v
		case "client_key_file", "client_key_path", "key_file":
			p.IoTDBOptions.ClientKeyFile = v
		case "server_name":
			p.IoTDBOptions.ServerName = v
		default:
			return fail()
		}
	}
	p.Name = "IoTDB · " + p.Host
	p, err = NormalizeProfile(p)
	if err != nil {
		return fail()
	}
	return URIImport{Profile: p, Password: password}, nil
}

func hasQueryKey(values url.Values, key string) bool {
	_, ok := values[key]
	return ok
}
