package connections

import (
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// SchemaAgentOptions pins the product-specific native or Java package.
type SchemaAgentOptions struct {
	packageConnectionOptions
	CAFile         string `json:"ca_file,omitempty"`
	ClientCertFile string `json:"client_cert_file,omitempty"`
	ClientKeyFile  string `json:"client_key_file,omitempty"`
}

// ValidVastbaseTLSFile permits an optional absolute path, never file contents.
func ValidVastbaseTLSFile(path string) bool {
	return path == "" || filepath.IsAbs(path) && validEngineText(path, 4096)
}

func (k Kind) IsSchemaAgent() bool {
	return k == Xugu || k == YashanDB || k == Oscar || k == Vastbase || k == GBase8s || k == GBase8a || k == GBase8c || k == HighGo || k == Cache || k == UXDB || k == Vertica
}

var schemaAgentDatabase = regexp.MustCompile(`^[\p{L}\p{N}_][\p{L}\p{N}_$-]{0,127}$`)

func normalizeSchemaAgent(p Profile) (Profile, error) {
	a := p.SchemaAgentOptions
	if strings.ContainsAny(p.Host, ",") || strings.TrimSpace(p.Username) != p.Username || strings.Contains(p.Username, ";") || p.Port == 0 || p.MySQLAdvanced != (MySQLAdvanced{}) || a.Version != 1 || a.ConnectTimeoutSeconds < 1 || a.DriverDirectory != "" && (!filepath.IsAbs(a.DriverDirectory) || !validEngineText(a.DriverDirectory, 4096)) {
		return p, ErrInvalid
	}
	if p.Kind == Vastbase {
		if p.TLSMode == "" {
			p.TLSMode = "disable" // Profiles saved before TLS support.
		}
		switch p.TLSMode {
		case "disable", "require":
			if a.CAFile != "" {
				return p, ErrInvalid
			}
		case "verify-ca", "verify-full":
			if !ValidVastbaseTLSFile(a.CAFile) {
				return p, ErrInvalid
			}
		default:
			return p, ErrInvalid
		}
		if (a.ClientCertFile == "") != (a.ClientKeyFile == "") || p.TLSMode == "disable" && a.ClientCertFile != "" || !ValidVastbaseTLSFile(a.ClientCertFile) || !ValidVastbaseTLSFile(a.ClientKeyFile) {
			return p, ErrInvalid
		}
	} else if p.TLSMode != "" || a.CAFile != "" || a.ClientCertFile != "" || a.ClientKeyFile != "" {
		return p, ErrInvalid
	}
	_, err := normalizeJDBCServer(managedJDBCServer{Host: p.Host, Port: int(p.Port), Database: p.Database, Username: p.Username, DriverVersion: a.DriverVersion, DriverSHA256: a.DriverSHA256, ConnectTimeoutSeconds: a.ConnectTimeoutSeconds, QueryTimeoutSeconds: a.QueryTimeoutSeconds}, int(p.Port), schemaAgentDatabase, true)
	return p, err
}

// ValidSchemaAgentPassword allows empty drafts. The native Xugu DSN trims
// values and interprets semicolons as property separators.
func ValidSchemaAgentPassword(kind Kind, v string) bool {
	if !utf8.ValidString(v) || len(v) > 65536 || strings.ContainsRune(v, 0) {
		return false
	}
	switch kind {
	case Xugu:
		return strings.TrimSpace(v) == v && !strings.ContainsAny(v, ";\r\n")
	case YashanDB, Oscar, Vastbase, GBase8a, GBase8s, GBase8c, HighGo, UXDB, Cache, Vertica:
		return true
	}
	return false
}
