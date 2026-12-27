package connections

import "strings"

type KafkaOptions struct {
	Version               int    `json:"version"`
	ConnectTimeoutSeconds int    `json:"connect_timeout_seconds"`
	GroupID               string `json:"group_id"`
	Topic                 string `json:"topic,omitempty"`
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
	valid := func(s string) bool { return s == "" || len(s) <= 255 && !strings.ContainsAny(s, "\x00\r\n") }
	if o.Version != 1 || o.ConnectTimeoutSeconds < 1 || o.ConnectTimeoutSeconds > 300 || o.GroupID == "" || !valid(o.GroupID) || !valid(o.Topic) {
		return o, ErrInvalid
	}
	return o, nil
}
