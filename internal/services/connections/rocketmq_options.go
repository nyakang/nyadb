package connections

import "strings"

type RocketMQOptions struct {
	Version               int    `json:"version"`
	NameServerPort        uint16 `json:"name_server_port"`
	ConnectTimeoutSeconds int    `json:"connect_timeout_seconds"`
	GroupID               string `json:"group_id"`
	Topic                 string `json:"topic,omitempty"`
}

func DefaultRocketMQOptions() RocketMQOptions {
	return RocketMQOptions{Version: 1, NameServerPort: 9876, ConnectTimeoutSeconds: 15, GroupID: "nyadb", Topic: "nyadb"}
}
func NormalizeRocketMQOptions(o RocketMQOptions) (RocketMQOptions, error) {
	if o == (RocketMQOptions{}) {
		o = DefaultRocketMQOptions()
	}
	if o.NameServerPort == 0 {
		o.NameServerPort = 9876
	}
	if o.ConnectTimeoutSeconds == 0 {
		o.ConnectTimeoutSeconds = 15
	}
	valid := func(s string) bool { return s == "" || len(s) <= 255 && !strings.ContainsAny(s, "\x00\r\n") }
	if o.Version != 1 || o.ConnectTimeoutSeconds < 1 || o.ConnectTimeoutSeconds > 300 || o.GroupID == "" || !valid(o.GroupID) || !valid(o.Topic) {
		return o, ErrInvalid
	}
	return o, nil
}
