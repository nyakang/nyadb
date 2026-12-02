package localdb

import (
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func decodeVictoriaMetricsSavedOptions(p *connections.Profile, raw string) error {
	var envelope engineOptionsEnvelope
	var fields, options map[string]json.RawMessage
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if raw == "" || len(raw) > 128<<10 || !utf8.ValidString(raw) || !validNativeSavedUnicode(raw) || !uniqueNativeAuthOptionsJSON(raw) || d.Decode(&envelope) != nil || d.Decode(new(any)) != io.EOF || json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || envelope.Version != 1 || envelope.Kind != connections.VictoriaMetrics || envelope.VictoriaMetrics == nil || envelope.VictoriaMetrics.Version != 1 || fields["version"] == nil || fields["kind"] == nil || fields["victoriametrics"] == nil || json.Unmarshal(fields["victoriametrics"], &options) != nil {
		return connections.ErrInvalid
	}
	for _, key := range []string{"version", "auth", "api_path", "lookback", "connect_timeout_seconds", "request_timeout_seconds"} {
		if options[key] == nil {
			return connections.ErrInvalid
		}
	}
	for key, value := range options {
		switch key {
		case "version", "auth", "api_path", "lookback", "connect_timeout_seconds", "request_timeout_seconds", "ca_file", "server_name":
		default:
			return connections.ErrInvalid
		}
		if strings.TrimSpace(string(value)) == "null" {
			return connections.ErrInvalid
		}
	}
	candidate := *p
	candidate.VictoriaMetricsOptions = *envelope.VictoriaMetrics
	checked, err := connections.NormalizeProfile(candidate)
	if err != nil {
		return err
	}
	*p = checked
	return nil
}
