package localdb

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func decodeInfluxDB3SavedOptions(p *connections.Profile, raw string) error {
	var envelope engineOptionsEnvelope
	var fields map[string]json.RawMessage
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if raw == "" || len(raw) > 128<<10 || !uniqueNativeAuthOptionsJSON(raw) || d.Decode(&envelope) != nil || d.Decode(new(any)) != io.EOF || json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || envelope.Version != 1 || envelope.Kind != connections.InfluxDB3 || envelope.InfluxDB3 == nil || envelope.InfluxDB3.Version != 1 || fields["version"] == nil || fields["kind"] == nil || fields["influxdb3"] == nil {
		return connections.ErrInvalid
	}
	p.InfluxDB3Options = *envelope.InfluxDB3
	checked, e := connections.NormalizeProfile(*p)
	*p = checked
	return e
}
