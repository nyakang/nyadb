package connections

import (
	"encoding/hex"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	PhoenixDirect      = "direct"
	PhoenixQueryServer = "query-server"
)

type PhoenixOptions struct {
	packageConnectionOptions
	Mode string `json:"mode"`
}

func (a PhoenixOptions) DriverClass() string {
	switch a.Mode {
	case PhoenixDirect:
		return "org.apache.phoenix.jdbc.PhoenixDriver"
	case PhoenixQueryServer:
		return "org.apache.phoenix.queryserver.client.Driver"
	}
	return ""
}

var phoenixHost = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,252}$`)

func normalizePhoenixProfile(p Profile) (Profile, error) {
	a := p.PhoenixOptions
	if !phoenixHost.MatchString(p.Host) || p.Port == 0 || p.Username != "" || p.Database != "" || p.TLSMode != "" || p.MySQLAdvanced != (MySQLAdvanced{}) || a.Version != 1 || a.DriverClass() == "" || a.ConnectTimeoutSeconds < 1 || a.ConnectTimeoutSeconds > 300 || a.QueryTimeoutSeconds < 0 || a.QueryTimeoutSeconds > 3600 {
		return p, ErrInvalid
	}
	if a.DriverDirectory != "" && (!filepath.IsAbs(a.DriverDirectory) || !validEngineText(a.DriverDirectory, 4096)) {
		return p, ErrInvalid
	}
	if a.DriverVersion != "" || a.DriverSHA256 != "" {
		if !jdbcPackageVersion.MatchString(a.DriverVersion) || len(a.DriverSHA256) != 64 || a.DriverSHA256 != strings.ToLower(a.DriverSHA256) {
			return p, ErrInvalid
		}
		if _, err := hex.DecodeString(a.DriverSHA256); err != nil {
			return p, ErrInvalid
		}
	}
	return p, nil
}

// Accept only the two tested DBX URL forms. Arbitrary direct URL properties
// flow into HBase Configuration and must never be passed through from a URI.
func parsePhoenixURI(target string) (URIImport, error) {
	p, _ := Defaults(Phoenix)
	if strings.HasPrefix(target, "thin:") {
		var ok bool
		target, ok = strings.CutPrefix(target, "thin:url=http://")
		if !ok {
			return URIImport{}, ErrURIOptions
		}
		target, ok = strings.CutSuffix(target, ";serialization=PROTOBUF")
		if !ok {
			return URIImport{}, ErrURIOptions
		}
		p.PhoenixOptions.Mode, p.Port = PhoenixQueryServer, 8765
	} else {
		target = strings.TrimSuffix(target, ":/hbase")
	}
	if strings.ContainsAny(target, "/?#%;@") || strings.HasSuffix(target, ":") || strings.Count(target, ":") > 1 {
		return URIImport{}, ErrURIOptions
	}
	u, err := url.Parse("phoenix://" + target)
	if err != nil || u.User != nil || u.Host == "" {
		return URIImport{}, ErrURI
	}
	p.Host = u.Hostname()
	if raw := u.Port(); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 16)
		if err != nil || n == 0 {
			return URIImport{}, ErrURI
		}
		p.Port = uint16(n)
	}
	p.Name = "Apache Phoenix · " + p.Host
	p, err = NormalizeProfile(p)
	if err != nil {
		return URIImport{}, ErrURI
	}
	return URIImport{Profile: p}, nil
}
