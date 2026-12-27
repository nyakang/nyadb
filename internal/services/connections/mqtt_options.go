package connections

import (
	"encoding/json"
	"strings"
)

// MQTTOptions keeps broker-client settings that are safe to persist. Passwords
// and certificate contents remain in the credential vault or filesystem.
type MQTTOptions struct {
	Version               int         `json:"version"`
	ClientID              string      `json:"client_id,omitempty"`
	ProtocolVersion       string      `json:"protocol_version"`
	Transport             string      `json:"transport"`
	WebSocketPath         string      `json:"websocket_path,omitempty"`
	CAFile                string      `json:"ca_file,omitempty"`
	ClientCertFile        string      `json:"client_cert_file,omitempty"`
	ClientKeyFile         string      `json:"client_key_file,omitempty"`
	SavedTopics           []MQTTTopic `json:"saved_topics,omitempty"`
	TLSSkipVerify         bool        `json:"tls_skip_verify,omitempty"`
	KeepAliveSeconds      int         `json:"keep_alive_seconds"`
	ConnectTimeoutSeconds int         `json:"connect_timeout_seconds"`
	MaxPacketSizeBytes    int         `json:"max_packet_size_bytes"`
}

// MQTTTopic is a non-secret saved subscription restored on a later connection.
type MQTTTopic struct {
	Topic   string `json:"topic"`
	Alias   string `json:"alias,omitempty"`
	QoS     int    `json:"qos"`
	NoLocal bool   `json:"no_local,omitempty"`
	Enabled bool   `json:"enabled"`
}

func (t *MQTTTopic) UnmarshalJSON(data []byte) error {
	type plain MQTTTopic
	var value plain
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if _, ok := fields["enabled"]; !ok {
		value.Enabled = true
	}
	*t = MQTTTopic(value)
	return nil
}

func DefaultMQTTOptions() MQTTOptions {
	return MQTTOptions{Version: 1, ProtocolVersion: "v5", Transport: "tcp", WebSocketPath: "/mqtt", KeepAliveSeconds: 60, ConnectTimeoutSeconds: 30, MaxPacketSizeBytes: 16 << 20}
}

func NormalizeMQTTOptions(o MQTTOptions) (MQTTOptions, error) {
	if mqttOptionsEmpty(o) {
		o = DefaultMQTTOptions()
	}
	if o.WebSocketPath == "" {
		o.WebSocketPath = "/mqtt"
	}
	for _, topic := range o.SavedTopics {
		if topic.Topic == "" || len(topic.Topic) > 65535 || topic.QoS < 0 || topic.QoS > 2 || len(topic.Alias) > 128 || strings.ContainsAny(topic.Topic+topic.Alias, "\x00\r\n") {
			return o, ErrInvalid
		}
	}
	if o.Version != 1 || o.ProtocolVersion != "v3" && o.ProtocolVersion != "v4" && o.ProtocolVersion != "v5" || o.Transport != "tcp" && o.Transport != "websocket" || o.WebSocketPath[0] != '/' || len(o.WebSocketPath) > 256 || strings.ContainsAny(o.WebSocketPath, "\x00\r\n?#") || len(o.CAFile) > 1024 || len(o.ClientCertFile) > 1024 || len(o.ClientKeyFile) > 1024 || strings.ContainsAny(o.CAFile+o.ClientCertFile+o.ClientKeyFile, "\x00\r\n") || o.ClientCertFile == "" != (o.ClientKeyFile == "") || o.KeepAliveSeconds < 1 || o.KeepAliveSeconds > 3600 || o.ConnectTimeoutSeconds < 1 || o.ConnectTimeoutSeconds > 300 || o.MaxPacketSizeBytes < 1024 || o.MaxPacketSizeBytes > 268435455 || len(o.ClientID) > 128 || strings.ContainsAny(o.ClientID, "\x00\r\n") {
		return o, ErrInvalid
	}
	return o, nil
}

func mqttOptionsEmpty(o MQTTOptions) bool {
	return o.Version == 0 && o.ClientID == "" && o.ProtocolVersion == "" && o.Transport == "" && o.WebSocketPath == "" && o.CAFile == "" && o.ClientCertFile == "" && o.ClientKeyFile == "" && len(o.SavedTopics) == 0 && !o.TLSSkipVerify && o.KeepAliveSeconds == 0 && o.ConnectTimeoutSeconds == 0 && o.MaxPacketSizeBytes == 0
}
