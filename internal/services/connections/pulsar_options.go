package connections

import "strings"

type PulsarOptions struct {
	Version               int    `json:"version"`
	AdminPort             uint16 `json:"admin_port"`
	Tenant                string `json:"tenant"`
	Namespace             string `json:"namespace"`
	Subscription          string `json:"subscription"`
	Topic                 string `json:"topic,omitempty"`
	Partitions            int    `json:"partitions"`
	ConnectTimeoutSeconds int    `json:"connect_timeout_seconds"`
	CAFile                string `json:"ca_file,omitempty"`
	ClientCertFile        string `json:"client_cert_file,omitempty"`
	ClientKeyFile         string `json:"client_key_file,omitempty"`
	ServerName            string `json:"server_name,omitempty"`
	InsecureSkipVerify    bool   `json:"insecure_skip_verify,omitempty"`
}

func DefaultPulsarOptions() PulsarOptions {
	return PulsarOptions{Version: 1, AdminPort: 8080, Tenant: "public", Namespace: "default", Subscription: "nyadb", Topic: "nyadb", Partitions: 1, ConnectTimeoutSeconds: 15}
}

func NormalizePulsarOptions(o PulsarOptions) (PulsarOptions, error) {
	if o == (PulsarOptions{}) {
		o = DefaultPulsarOptions()
	}
	if o.AdminPort == 0 {
		o.AdminPort = 8080
	}
	if o.ConnectTimeoutSeconds == 0 {
		o.ConnectTimeoutSeconds = 15
	}
	if o.Partitions == 0 {
		o.Partitions = 1
	}
	valid := func(s string) bool { return len(s) > 0 && len(s) <= 255 && !strings.ContainsAny(s, "\x00\r\n/ ") }
	if o.Version != 1 || o.AdminPort == 0 || o.ConnectTimeoutSeconds < 1 || o.ConnectTimeoutSeconds > 300 || o.Partitions < 1 || o.Partitions > 1000 || !valid(o.Tenant) || !valid(o.Namespace) || !valid(o.Subscription) || o.Topic != "" && !valid(o.Topic) || len(o.CAFile) > 4096 || len(o.ClientCertFile) > 4096 || len(o.ClientKeyFile) > 4096 || len(o.ServerName) > 253 || strings.ContainsAny(o.ServerName, "@/?#!\\ \t\r\n") || (o.ClientCertFile == "") != (o.ClientKeyFile == "") {
		return o, ErrInvalid
	}
	return o, nil
}
