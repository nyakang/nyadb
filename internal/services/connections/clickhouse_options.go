package connections

import (
	"fmt"
	"strings"
)

// ClickHouseOptions contains certificate material for the native TCP client.
// Passwords remain in the vault and are not part of this value.
type ClickHouseOptions struct {
	CAFile             string `json:"ca_file,omitempty"`
	ClientCertFile     string `json:"client_cert_file,omitempty"`
	ClientKeyFile      string `json:"client_key_file,omitempty"`
	ServerName         string `json:"server_name,omitempty"`
	InsecureSkipVerify bool   `json:"insecure_skip_verify,omitempty"`
}

func NormalizeClickHouseOptions(o ClickHouseOptions, mode string) (ClickHouseOptions, error) {
	if len(o.CAFile) > 4096 || len(o.ClientCertFile) > 4096 || len(o.ClientKeyFile) > 4096 || len(o.ServerName) > 253 || strings.ContainsAny(o.ServerName, "@/?#!\\ \t\r\n") || (o.ClientCertFile == "") != (o.ClientKeyFile == "") || mode == "disable" && (o.CAFile != "" || o.ClientCertFile != "" || o.ClientKeyFile != "" || o.ServerName != "" || o.InsecureSkipVerify) || mode == "verify-full" && o.InsecureSkipVerify {
		return o, fmt.Errorf("%w: invalid ClickHouse TLS options", ErrInvalid)
	}
	return o, nil
}
