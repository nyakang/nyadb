package localdb

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func decodeInfluxDBSavedOptions(p *connections.Profile, raw string) error {
	var envelope engineOptionsEnvelope
	var fields map[string]json.RawMessage
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if raw == "" || len(raw) > 128<<10 || !uniqueNativeAuthOptionsJSON(raw) || d.Decode(&envelope) != nil || d.Decode(new(any)) != io.EOF ||
		json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || envelope.Version != 1 || envelope.Kind != connections.InfluxDB ||
		envelope.InfluxDB == nil || envelope.InfluxDB.Version != 1 || fields["version"] == nil || fields["kind"] == nil || fields["influxdb"] == nil {
		return connections.ErrInvalid
	}
	var options map[string]json.RawMessage
	if json.Unmarshal(fields["influxdb"], &options) != nil {
		return connections.ErrInvalid
	}
	for _, key := range []string{"version", "server_version", "language", "auth", "connect_timeout_seconds", "request_timeout_seconds"} {
		if options[key] == nil {
			return connections.ErrInvalid
		}
	}
	for key, value := range options {
		if string(value) == "null" {
			return connections.ErrInvalid
		}
		switch key {
		case "version", "server_version", "language", "auth", "organization", "ca_file", "server_name", "api_path", "url_params", "connect_timeout_seconds", "request_timeout_seconds":
		default:
			return connections.ErrInvalid
		}
	}
	// Stored profiles have an explicit mode; legacy URI defaults must never
	// turn missing/corrupt saved authentication or query settings into V1.
	candidate := *p
	candidate.InfluxDBOptions = *envelope.InfluxDB
	checked, err := connections.NormalizeProfile(candidate)
	if err != nil {
		return err
	}
	*p = checked
	return nil
}
