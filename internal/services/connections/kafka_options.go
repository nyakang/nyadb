package connections

import "strings"

type KafkaOptions struct {
	Version               int    `json:"version"`
	ConnectTimeoutSeconds int    `json:"connect_timeout_seconds"`
	GroupID               string `json:"group_id"`
	Topic                 string `json:"topic,omitempty"`
	CAFile                string `json:"ca_file,omitempty"`
	ClientCertFile        string `json:"client_cert_file,omitempty"`
	ClientKeyFile         string `json:"client_key_file,omitempty"`
	ServerName            string `json:"server_name,omitempty"`
	InsecureSkipVerify    bool   `json:"insecure_skip_verify,omitempty"`
	SASLMechanism         string `json:"sasl_mechanism,omitempty"`
}

func DefaultKafkaOptions() KafkaOptions {
	return KafkaOptions{Version: 1, ConnectTimeoutSeconds: 15, GroupID: "nyadb", Topic: "nyadb"}
}

func NormalizeKafkaOptions(o KafkaOptions) (KafkaOptions, error) {
	if o == (KafkaOptions{}) {
		o = DefaultKafkaOptions()
	}
	if o.ConnectTimeoutSeconds == 0 {
		o.ConnectTimeoutSeconds = 15
	}
	if o.SASLMechanism == "" {
		o.SASLMechanism = "none"
	}
	valid := func(s string) bool { return s == "" || len(s) <= 255 && !strings.ContainsAny(s, "\x00\r\n") }
	if o.Version != 1 || o.ConnectTimeoutSeconds < 1 || o.ConnectTimeoutSeconds > 300 || o.GroupID == "" || !valid(o.GroupID) || !valid(o.Topic) || len(o.CAFile) > 4096 || len(o.ClientCertFile) > 4096 || len(o.ClientKeyFile) > 4096 || len(o.ServerName) > 253 || strings.ContainsAny(o.ServerName, "@/?#!\\ \t\r\n") || (o.ClientCertFile == "") != (o.ClientKeyFile == "") || o.SASLMechanism != "none" && o.SASLMechanism != "plain" && o.SASLMechanism != "scram-sha-256" && o.SASLMechanism != "scram-sha-512" {
		return o, ErrInvalid
	}
	return o, nil
}
