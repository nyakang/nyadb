package localdb

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func decodeDynamoDBSavedOptions(p *connections.Profile, raw string) error {
	var envelope engineOptionsEnvelope
	var fields map[string]json.RawMessage
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if raw == "" || len(raw) > 128<<10 || !uniqueNativeAuthOptionsJSON(raw) || d.Decode(&envelope) != nil || d.Decode(new(any)) != io.EOF || json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || envelope.Version != 1 || envelope.Kind != connections.DynamoDB || envelope.DynamoDB == nil || fields["version"] == nil || fields["kind"] == nil || fields["dynamodb"] == nil {
		return connections.ErrInvalid
	}
	var options map[string]json.RawMessage
	if json.Unmarshal(fields["dynamodb"], &options) != nil {
		return connections.ErrInvalid
	}
	for _, key := range []string{"version", "connect_timeout_seconds", "request_timeout_seconds"} {
		if options[key] == nil {
			return connections.ErrInvalid
		}
	}
	for key, value := range options {
		if string(value) == "null" {
			return connections.ErrInvalid
		}
		switch key {
		case "version", "ca_file", "server_name", "connect_timeout_seconds", "request_timeout_seconds":
		default:
			return connections.ErrInvalid
		}
	}
	p.DynamoDBOptions = *envelope.DynamoDB
	checked, err := connections.NormalizeProfile(*p)
	*p = checked
	return err
}
