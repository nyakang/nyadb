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
	if o.Version != 1 || o.AdminPort == 0 || o.ConnectTimeoutSeconds < 1 || o.ConnectTimeoutSeconds > 300 || o.Partitions < 1 || o.Partitions > 1000 || !valid(o.Tenant) || !valid(o.Namespace) || !valid(o.Subscription) || o.Topic != "" && !valid(o.Topic) {
		return o, ErrInvalid
	}
	return o, nil
}
