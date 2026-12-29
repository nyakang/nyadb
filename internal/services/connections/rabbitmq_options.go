package connections

import (
	"strings"
	"unicode/utf8"
)

// RabbitMQOptions contains non-secret AMQP and management settings. Passwords
// continue to come from the session credential path.
type RabbitMQOptions struct {
	Version               int    `json:"version"`
	VHost                 string `json:"vhost"`
	ManagementPort        uint16 `json:"management_port"`
	ConnectTimeoutSeconds int    `json:"connect_timeout_seconds"`
	Queue                 string `json:"queue,omitempty"`
	Exchange              string `json:"exchange,omitempty"`
	RoutingKey            string `json:"routing_key,omitempty"`
	CAFile                string `json:"ca_file,omitempty"`
	ClientCertFile        string `json:"client_cert_file,omitempty"`
	ClientKeyFile         string `json:"client_key_file,omitempty"`
	ServerName            string `json:"server_name,omitempty"`
	InsecureSkipVerify    bool   `json:"insecure_skip_verify,omitempty"`
}

func DefaultRabbitMQOptions() RabbitMQOptions {
	return RabbitMQOptions{Version: 1, VHost: "/", ManagementPort: 15672, ConnectTimeoutSeconds: 15, Queue: "nyadb", RoutingKey: "nyadb"}
}

func NormalizeRabbitMQOptions(o RabbitMQOptions) (RabbitMQOptions, error) {
	if o == (RabbitMQOptions{}) {
		o = DefaultRabbitMQOptions()
	}
	if o.VHost == "" {
		o.VHost = "/"
	}
	if o.ManagementPort == 0 {
		o.ManagementPort = 15672
	}
	if o.ConnectTimeoutSeconds == 0 {
		o.ConnectTimeoutSeconds = 15
	}
	valid := func(v string, max int) bool {
		return v == "" || utf8.ValidString(v) && utf8.RuneCountInString(v) <= max && !strings.ContainsAny(v, "\x00\r\n")
	}
	if o.Version != 1 || o.ManagementPort == 0 || o.ConnectTimeoutSeconds < 1 || o.ConnectTimeoutSeconds > 300 || !valid(o.VHost, 256) || !valid(o.Queue, 255) || !valid(o.Exchange, 255) || !valid(o.RoutingKey, 255) || len(o.CAFile) > 4096 || len(o.ClientCertFile) > 4096 || len(o.ClientKeyFile) > 4096 || len(o.ServerName) > 253 || strings.ContainsAny(o.ServerName, "@/?#!\\ \t\r\n") || (o.ClientCertFile == "") != (o.ClientKeyFile == "") {
		return o, ErrInvalid
	}
	return o, nil
}
